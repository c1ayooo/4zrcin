package main

// 投递历史的持久层（docs/notify.md「投递历史」）。
//
// 交付语义由操作员定死：历史**随项目**，落项目目录，只有项目删除才消失；
// 实例级事件（节点上下线等无项目事件）落实例根的同一格式文件。每次状态
// 变化追加一行 JSON（notify.Delivery），读取时按投递 id 折叠取最新——
// 追加是 O(1) 且崩溃只会少最后半行，不会损坏既有记录。
//
// 之前的历史是引擎内存里的环形缓冲，重启即清空，操作员看到的是断的；
// 引擎（4znotify DeliverySink）现在把每次变化推到这里，本文件只负责
// 「存到哪、怎么折叠、怎么封顶」。

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/c1ayooo/4znotify/notify"
)

const (
	// maxDeliveryRecords 是折叠后保留的记录上限（与引擎内存口径一致）。
	maxDeliveryRecords = 500
	// deliveryCompactBytes 超过即压缩：文件里多数行是同一记录的旧状态，
	// 折叠一次能缩回上限以内。
	deliveryCompactBytes = 1 << 20
)

type deliveryLog struct {
	mu           sync.Mutex
	instancePath string
	// dirFor 把事件携带的 projectID 翻译成项目目录；查不到（项目已删/未启动）
	// 回落实例文件，记录不丢。
	dirFor func(projectID string) string
	// allDirs 枚举全部项目目录，供实例面的历史合并读取。
	allDirs func() []string
}

func newDeliveryLog(instancePath string, dirFor func(string) string, allDirs func() []string) *deliveryLog {
	return &deliveryLog{instancePath: instancePath, dirFor: dirFor, allDirs: allDirs}
}

func (l *deliveryLog) Record(d notify.Delivery) {
	if l == nil {
		return
	}
	line, err := json.Marshal(d)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	path := l.pathFor(d.Project)
	if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	if st, err := os.Stat(path); err == nil && st.Size() > deliveryCompactBytes {
		l.compactLocked(path)
	}
}

// All 返回折叠后的全部投递历史（新→旧，封顶 maxDeliveryRecords）。
// 实例文件与所有项目文件合并——接口是实例面，跨项目一起看，project 字段区分来源。
func (l *deliveryLog) All() []notify.Delivery {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	byID := map[string]notify.Delivery{}
	absorb := func(path string) {
		f, err := os.Open(path)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var d notify.Delivery
			if json.Unmarshal(sc.Bytes(), &d) != nil || d.ID == "" {
				continue
			}
			if cur, ok := byID[d.ID]; !ok || !d.UpdatedAt.Before(cur.UpdatedAt) {
				byID[d.ID] = d
			}
		}
	}
	absorb(l.instancePath)
	for _, dir := range l.projectDirs() {
		absorb(filepath.Join(dir, "notify-deliveries.jsonl"))
	}
	out := make([]notify.Delivery, 0, len(byID))
	for _, d := range byID {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > maxDeliveryRecords {
		out = out[:maxDeliveryRecords]
	}
	return out
}

func (l *deliveryLog) pathFor(project string) string {
	if project != "" && l.dirFor != nil {
		if dir := l.dirFor(project); dir != "" {
			return filepath.Join(dir, "notify-deliveries.jsonl")
		}
	}
	return l.instancePath
}

func (l *deliveryLog) projectDirs() []string {
	if l.allDirs == nil {
		return nil
	}
	return l.allDirs()
}

// compactLocked 折叠单文件到上限以内，要求已持有 l.mu。
func (l *deliveryLog) compactLocked(path string) {
	byID := map[string]notify.Delivery{}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var d notify.Delivery
		if json.Unmarshal(sc.Bytes(), &d) != nil || d.ID == "" {
			continue
		}
		if cur, ok := byID[d.ID]; !ok || !d.UpdatedAt.Before(cur.UpdatedAt) {
			byID[d.ID] = d
		}
	}
	f.Close()
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	// 保留最新的 maxDeliveryRecords 条。
	sort.Slice(ids, func(i, j int) bool {
		return byID[ids[i]].UpdatedAt.After(byID[ids[j]].UpdatedAt)
	})
	if len(ids) > maxDeliveryRecords {
		ids = ids[:maxDeliveryRecords]
	}
	tmp := path + ".tmp"
	w, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	for _, id := range ids {
		line, err := json.Marshal(byID[id])
		if err != nil {
			continue
		}
		_, _ = w.Write(append(line, '\n'))
	}
	_ = w.Close()
	_ = os.Rename(tmp, path)
}
