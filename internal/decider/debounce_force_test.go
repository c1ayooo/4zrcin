package decider

import (
	"context"
	"testing"
	"time"
)

// 失败场景（2026-12-15 实测，样本 p-ew4wfh）：操作员消息到回复要 131–460 秒，
// 其中一部分是纯等待——强制唤醒（操作员、重启恢复、截止时间）到了以后，
// debounce 仍要等满一个 3 秒安静窗才进轮次。安静窗是为合并普通事实突发存在
// 的，对明确要的这一轮只是又一段死等。
//
// 边界：只有 isForced 的唤醒插队；普通唤醒照旧合并、照旧刷新安静窗（下面的
// 普通用例把安静窗拉长到 1 秒，若实现错误地放行普通唤醒，会在几十毫秒内返回）。
func TestDebounceForcedWakeStartsImmediately(t *testing.T) {
	r := NewRunner(nil, nil, "")
	r.Debounce = 1 * time.Second
	ctx := context.Background()

	start := time.Now()
	got, ok := r.debounce(ctx, "operator")
	if !ok || got != "operator" {
		t.Fatalf("debounce(forced) = (%q, %v), want (operator, true)", got, ok)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("a forced wake waited %v inside the quiet window; it must start the round now", elapsed)
	}
}

// 等待中途来的强制唤醒同样插队：普通唤醒先进了去抖，强制唤醒一到立即以其
// 为理由返回，不等安静窗。
func TestDebounceForcedWakePreemptsPendingNormalWake(t *testing.T) {
	r := NewRunner(nil, nil, "")
	r.Debounce = 1 * time.Second
	ctx := context.Background()

	done := make(chan string, 1)
	go func() {
		got, ok := r.debounce(ctx, "change")
		if ok {
			done <- got
		}
	}()
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case r.wake <- "change":
		case <-deadline:
			t.Fatal("debounce did not consume the pending normal wake")
		}
		// wake 容量 1：送进去一次就够了，随后送强制唤醒。
		break
	}
	r.Wake("operator")

	start := time.Now()
	select {
	case got := <-done:
		if got != "operator" {
			t.Fatalf("the forced wake returned %q, want operator", got)
		}
		if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
			t.Fatalf("the forced wake still waited %v of the quiet window", elapsed)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("the forced wake did not preempt the debounce wait")
	}
}

// 普通唤醒保持原样：进安静窗，靠安静窗或 5 窗上限返回，不被放行。
func TestDebounceNormalWakeStillWaitsTheQuietWindow(t *testing.T) {
	r := NewRunner(nil, nil, "")
	r.Debounce = 300 * time.Millisecond
	ctx := context.Background()

	start := time.Now()
	got, ok := r.debounce(ctx, "change")
	if !ok || got != "change" {
		t.Fatalf("debounce(normal) = (%q, %v), want (change, true)", got, ok)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("a normal wake returned after %v; the quiet window must still merge bursts", elapsed)
	}
}
