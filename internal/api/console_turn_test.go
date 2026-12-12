package api

// IM 网关从 journal 读助手回合终态的复现测试。失败原因：只读到 message_delta
// 就回执会把半句话发进聊天；把 warning/error 当正文会冒充模型答复；草案 id
// 不回传会让 IM 侧误以为没有建议。这里用临时 journal 锁终态判定。

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAwaitConsoleRoundReadsFinalMessageAndDrafts(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := `{"v":1,"kind":"message_delta","text":"半句"}
{"v":1,"kind":"console_drafts","intent_ids":["d-1","d-2"]}
{"v":1,"kind":"message","role":"assistant","text":"完整答复"}
`
	if err := os.WriteFile(filepath.Join(dir, "runs", "r_test.jsonl"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{DataDir: dir}
	out, err := s.AwaitConsoleRound("r_test", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if out.Reply != "完整答复" {
		t.Fatalf("应取最终 message，而不是增量：%q", out.Reply)
	}
	if len(out.DraftIDs) != 2 || out.DraftIDs[0] != "d-1" {
		t.Fatalf("草案 id 没回传：%v", out.DraftIDs)
	}
}

func TestAwaitConsoleRoundReportsErrorInsteadOfSilence(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := "{\"v\":1,\"kind\":\"error\",\"text\":\"模型调用失败：额度耗尽\"}\n"
	if err := os.WriteFile(filepath.Join(dir, "runs", "r_bad.jsonl"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Server{DataDir: dir}
	_, err := s.AwaitConsoleRound("r_bad", time.Second)
	if err == nil || err.Error() != "模型调用失败：额度耗尽" {
		t.Fatalf("应把 journal 里的错误原样上报，得到 %v", err)
	}
}
