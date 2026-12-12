package api

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// Degraded start (D101): the console serves while the local host's provider is
// not ready, but dispatch into that host is refused with one actionable error
// instead of a run that dies in milliseconds inside the harness.
func TestDegradedLocalHostRefusesDispatch(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))
	s.LocalNode = "local"
	ready := false
	s.LocalHostStatus = func() host.HostStatus {
		return host.HostStatus{Ready: ready, Online: true, LastError: "API error (402): Insufficient Balance"}
	}
	in, err := st.CreateIntent(model.Intent{Title: "宿主未就绪"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
		time.Sleep(150 * time.Millisecond)
	})

	if _, err := s.StartRun(in.ID); err == nil || !strings.Contains(err.Error(), "本机宿主未就绪") {
		t.Fatalf("dispatch on a degraded host = %v, want the degraded refusal", err)
	}
	ready = true
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("dispatch after the host became ready: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		return s.Lifecycle.RunActive(runID)
	})
}

// 失败原因：没有执行器的 Server 仍能通过准入，run 行落账后 dispatch 的 goroutine
// 在 s.Exec.Run 上解引用 nil 接口（api.go:2907，addr=0x20），整个测试进程 SIGSEGV
// 退出——不是可断言的失败，也没有失败原因可看，撞上的那次运行无法复跑。
// 边界：只锁「没有执行器 → 拒绝派发、不落 run 行、意图状态不变」；具体文案只要求
// 提到执行器，不锁整句。
func TestDispatchWithoutAnExecutorIsRefused(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "没有执行器"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.StartRun(in.ID); err == nil || !strings.Contains(err.Error(), "执行器") {
		t.Fatalf("dispatch without an executor = %v, want a refusal naming the executor", err)
	}
	if runs := st.Runs(); len(runs) != 0 {
		t.Fatalf("a refused dispatch left run rows: %+v", runs)
	}
	if got, _ := st.GetIntent(in.ID); got.Status != model.StatusPending || got.RunID != "" {
		t.Fatalf("a refused dispatch changed the direction: %+v", got)
	}
}

// The commander is a purpose run on the same local host, so D101's gate must
// cover it too: dispatching a round while the host is restarting burned a
// failed round whose harness error ("agent provider is nil") told the operator
// nothing actionable (D111).
func TestCommanderRefusesAnUnreadyLocalHost(t *testing.T) {
	s, ex, st := newCommanderServer(t)
	s.LocalNode = "local"
	ready := false
	s.LocalHostStatus = func() host.HostStatus {
		return host.HostStatus{Ready: ready, Online: true, LastError: "API error (402): Insufficient Balance"}
	}

	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮"), false); err == nil ||
		!strings.Contains(err.Error(), "Insufficient Balance") {
		t.Fatalf("commander round on a degraded host = %v, want the degraded refusal", err)
	}
	if ex.runs != 0 {
		t.Fatalf("harness executor ran %d time(s) while the host was not ready", ex.runs)
	}
	if runs := st.Runs(); len(runs) != 0 {
		t.Fatalf("refused round left run rows: %+v", runs)
	}

	ready = true
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮"), false); err != nil {
		t.Fatalf("commander round after the host became ready: %v", err)
	}
	if ex.runs != 1 {
		t.Fatalf("harness executor ran %d time(s), want 1", ex.runs)
	}
}
