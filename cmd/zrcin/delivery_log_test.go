package main

// 投递历史持久层的语义测试：交付要求是「随项目、重启不清、项目删除才消失」。
// 曾经的历史是引擎内存环形缓冲，重启即清空——这些测试防它回退。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4znotify/notify"
)

func delivery(id, project string, at time.Time) notify.Delivery {
	return notify.Delivery{ID: id, ChannelID: "c1", ChannelName: "飞书", Project: project,
		EventKind: notify.EventVulnRecorded, Title: "t", State: notify.StatePending,
		CreatedAt: at, UpdatedAt: at}
}

func TestDeliveryLogSurvivesReopenAndFoldsByID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notify-deliveries.jsonl")
	now := time.Now()
	l := newDeliveryLog(path, func(string) string { return "" }, func() []string { return nil })
	l.Record(delivery("d1", "", now))
	l.Record(delivery("d2", "", now))
	// 同一记录两次状态变化：后写覆盖。
	sent := delivery("d1", "", now.Add(time.Second))
	sent.State = notify.StateSent
	l.Record(sent)

	// 重开一个实例读同一路径：重启不清空。
	reopened := newDeliveryLog(path, func(string) string { return "" }, func() []string { return nil })
	all := reopened.All()
	if len(all) != 2 {
		t.Fatalf("折叠后应剩 2 条，得到 %d: %v", len(all), all)
	}
	byID := map[string]notify.Delivery{}
	for _, d := range all {
		byID[d.ID] = d
	}
	if byID["d1"].State != notify.StateSent {
		t.Fatalf("同 id 应取最新状态，得到 %v", byID["d1"])
	}
	if all[0].ID != "d1" {
		t.Fatalf("应按时间新→旧，得到 %v", all[0])
	}
}

func TestDeliveryLogPerProjectAndDeleteSemantics(t *testing.T) {
	root := t.TempDir()
	projDir := filepath.Join(root, "projects", "p1")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	l := newDeliveryLog(filepath.Join(root, "notify-deliveries.jsonl"),
		func(id string) string {
			if id == "p1" {
				return projDir
			}
			return ""
		},
		func() []string { return []string{projDir} })

	l.Record(delivery("d_proj", "p1", now))                // 随项目
	l.Record(delivery("d_inst", "", now.Add(time.Second))) // 实例级
	if _, err := os.Stat(filepath.Join(projDir, "notify-deliveries.jsonl")); err != nil {
		t.Fatalf("项目事件应落项目目录: %v", err)
	}
	if len(l.All()) != 2 {
		t.Fatalf("合并视图应含项目+实例两条，得到 %d", len(l.All()))
	}

	// 项目删除 = 目录消失：项目记录随之不可见，实例级仍在。
	if err := os.RemoveAll(projDir); err != nil {
		t.Fatal(err)
	}
	all := l.All()
	if len(all) != 1 || all[0].ID != "d_inst" {
		t.Fatalf("项目删除后应只剩实例级记录，得到 %v", all)
	}
}

func TestDeliveryLogCompactsWhenLarge(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "notify-deliveries.jsonl")
	now := time.Now()
	l := newDeliveryLog(path, nil, nil)
	// 每条记录写多版状态，把文件撑过压缩阈值。
	for i := 0; i < 400; i++ {
		id := "d" + time.Now().Format("150405") + string(rune('a'+i%26)) + string(rune('a'+i/26))
		for v := 0; v < 20; v++ {
			d := delivery(id, "", now.Add(time.Duration(i)*time.Second))
			d.Attempts = v
			l.Record(d)
		}
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > 2*1024*1024 {
		t.Fatalf("压缩应把文件控制在阈值内，实际 %d 字节", st.Size())
	}
	if got := len(l.All()); got > 500 {
		t.Fatalf("折叠后不应超过 500 条，得到 %d", got)
	}
	// 内容仍可解析。
	f, _ := os.Open(path)
	defer f.Close()
	sc := json.NewDecoder(f)
	var d notify.Delivery
	if err := sc.Decode(&d); err != nil {
		t.Fatalf("压缩后的文件应仍是合法 JSONL: %v", err)
	}
}
