package report

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// 完整报文：绝对 URL 请求行自带协议。
const replayAbsolutePacket = "GET http://10.0.0.1:8080/admin HTTP/1.1\r\nHost: 10.0.0.1:8080\r\nContent-Length: 0\r\n\r\n"

// 路径形式请求行：协议只能来自证据行 From 的 url:。
const replayPathPacket = "GET /admin HTTP/1.1\r\nHost: 10.0.0.1:8080\r\nContent-Length: 0\r\n\r\n"

// 截断报文：声明 10 字节正文只有 3 字节，replay 视为截断，不生成。
const replayTruncatedPacket = "POST /x HTTP/1.1\r\nHost: h.example\r\nContent-Length: 10\r\n\r\nabc"

func writeEvidenceFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 同一口径的两端：has_replay 统计与复现包组装都用 ReplayRequests。完整报文
// 才算可复现——垃圾文本与被截断的报文都不生成，Entry 的原因归 replay 包判。
func TestReplayRequestsPicksFullPackets(t *testing.T) {
	dir := t.TempDir()
	writeEvidenceFile(t, dir, "e_1-capture.http", replayAbsolutePacket)
	writeEvidenceFile(t, dir, "e_2-note.txt", "只是文本，不是报文")
	writeEvidenceFile(t, dir, "e_3-cut.http", replayTruncatedPacket)
	db := store.DB{Evidence: []model.Evidence{{ID: "e_1"}}}

	requests, err := ReplayRequests(dir, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 {
		t.Fatalf("only the full packet is replayable, got %d requests", len(requests))
	}
	if requests[0].ID != "e_1" {
		t.Fatalf("request id = %s, want the evidence id", requests[0].ID)
	}
	// 请求行的绝对 URL 自带协议，Scheme 取它。
	if requests[0].Scheme != "http" {
		t.Fatalf("scheme = %q, want http from the absolute request line", requests[0].Scheme)
	}
	if !strings.Contains(string(requests[0].Packet), "/admin") {
		t.Fatal("packet bytes lost")
	}
}

// 路径形式请求行没有协议：取证据行 From 的 url:。
func TestReplayRequestsSchemeFromEvidenceProvenance(t *testing.T) {
	dir := t.TempDir()
	writeEvidenceFile(t, dir, "e_9-req.http", replayPathPacket)
	db := store.DB{Evidence: []model.Evidence{{ID: "e_9", From: "url:https://a.example/x"}}}
	requests, err := ReplayRequests(dir, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].Scheme != "https" {
		t.Fatalf("scheme should come from the evidence provenance, got %+v", requests)
	}
}

// 协议拿不到就留空：replay 按留空处理（脚本回退 http://），不猜。
func TestReplayRequestsSchemeUnknownStaysEmpty(t *testing.T) {
	dir := t.TempDir()
	writeEvidenceFile(t, dir, "e_9-req.http", replayPathPacket)
	requests, err := ReplayRequests(dir, store.DB{})
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].Scheme != "" {
		t.Fatalf("unknown scheme must stay empty, got %+v", requests)
	}
}

// 没有 evidence 目录是「没有可复现请求」，不是错误。
func TestReplayRequestsMissingDirIsEmpty(t *testing.T) {
	requests, err := ReplayRequests(t.TempDir(), store.DB{})
	if err != nil {
		t.Fatalf("missing evidence dir = %v, want empty", err)
	}
	if len(requests) != 0 {
		t.Fatalf("requests = %+v", requests)
	}
	if replayable(t.TempDir(), store.DB{}) {
		t.Fatal("a report without an evidence directory has nothing to replay")
	}
}

// 组装：完整请求出 zip，没有完整请求返回 ErrNoReplay——下载端点据此 404，
// 不产出空包。
func TestBuildReplayArchive(t *testing.T) {
	dir := t.TempDir()
	writeEvidenceFile(t, dir, "e_1-capture.http", replayAbsolutePacket)
	writeEvidenceFile(t, dir, "e_3-cut.http", replayTruncatedPacket)
	db := store.DB{Evidence: []model.Evidence{{ID: "e_1"}}}

	zip, err := BuildReplayArchive(dir, db, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(zip) == 0 || !strings.Contains(string(zip[:2]), "PK") {
		t.Fatalf("zip bytes look wrong: %d bytes", len(zip))
	}

	if _, err := BuildReplayArchive(t.TempDir(), store.DB{}, time.Now()); err == nil {
		t.Fatal("no replayable request must be an error for the caller to answer 404")
	} else if err != ErrNoReplay {
		t.Fatalf("error = %v, want ErrNoReplay", err)
	}
}

// has_replay 在生成时定死：与下载同一口径（ReplayRequests），报告的证据副本里
// 有完整 HTTP 报文才为真；写进 report.json 后列表与详情原样带出。
func TestGenerateStampsHasReplay(t *testing.T) {
	for _, tc := range []struct {
		name     string
		evidence string
		want     bool
	}{
		{"http packet", replayAbsolutePacket, true},
		{"plain text", "只是文本证据", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			caseRoot := filepath.Join(root, "cases")
			if err := os.MkdirAll(filepath.Join(caseRoot, "in_1"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "capture.http"), []byte(tc.evidence), 0o644); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(filepath.Join(root, "ledger.json"))
			if err != nil {
				t.Fatal(err)
			}
			ev, err := st.AddEvidence(model.Evidence{
				IntentID: "in_1", URI: "in_1/capture.http", Name: "capture.http", Digest: digestOf([]byte(tc.evidence)),
			})
			if err != nil {
				t.Fatal(err)
			}
			fact, err := st.AddFact(model.Fact{
				IntentID: "in_1", Kind: "vuln", Title: "/admin 越权",
				EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass"}); err != nil {
				t.Fatal(err)
			}
			// The writer cites the evidence, so the generator copies it into the
			// report's evidence directory — the only place the classifier looks.
			evidenceRel := EvidenceDir + "/" + ev.ID + "-capture.http"
			ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
				writeCompleteReport(t, req.WorkDir, fact.ID, evidenceRel)
				return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
			}}
			g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}
			meta, err := g.Generate(context.Background())
			if err != nil {
				t.Fatalf("Generate: %v", err)
			}
			if meta.HasReplay != tc.want {
				t.Fatalf("has_replay = %v, want %v", meta.HasReplay, tc.want)
			}
			// report.json 里的同一字段：列表与详情读的就是它。
			reread, err := ReadMeta(g.Dir(meta.ID))
			if err != nil {
				t.Fatal(err)
			}
			if reread.HasReplay != tc.want {
				t.Fatalf("report.json has_replay = %v, want %v", reread.HasReplay, tc.want)
			}
		})
	}
}
