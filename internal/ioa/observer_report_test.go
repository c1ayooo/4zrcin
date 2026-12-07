package ioa

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Run 的按变化上报契约必须经过 Run 本身验证（回调由 Run 的轮询循环发出）：
// 同一条错误连报多轮只回调一次，错误内容变了再回调一次，之后成功回调一次
// nil 恢复，一直健康零回调。
func TestObserverRunReportsErrorsByChange(t *testing.T) {
	var polls atomic.Int32
	srv := observerHistoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch n := polls.Add(1); {
		case n <= 3:
			w.WriteHeader(http.StatusInternalServerError)
		case n == 4:
			w.WriteHeader(http.StatusForbidden)
		default:
			fmt.Fprint(w, `[]`)
		}
	})
	o, err := NewObserver(New(srv.URL, "", "local"), filepath.Join(t.TempDir(), "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []error
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go o.Run(ctx, 2*time.Millisecond, func(err error) {
		mu.Lock()
		got = append(got, err)
		mu.Unlock()
	})

	waitForReported(t, &mu, &got, 2)
	mu.Lock()
	first, second := got[0], got[1]
	mu.Unlock()
	if first == nil || second == nil || first.Error() == second.Error() {
		t.Fatalf("the two failures must be reported once each and differ: %v / %v", first, second)
	}

	// 之后成功：收到一次 nil 恢复。
	waitForReported(t, &mu, &got, 3)
	mu.Lock()
	recovery := got[2]
	n := len(got)
	mu.Unlock()
	if recovery != nil {
		t.Fatalf("recovery must report nil, got %v", recovery)
	}

	// 一直成功不再回调。
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(got) != n {
		t.Fatalf("healthy polls reported again: %v", got[n:])
	}
	cancel()
}

// 从头就成功：一次回调都没有。
func TestObserverRunStaysSilentWhileHealthy(t *testing.T) {
	srv := observerHistoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[]`)
	})
	o, err := NewObserver(New(srv.URL, "", "local"), filepath.Join(t.TempDir(), "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	reported := 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go o.Run(ctx, 2*time.Millisecond, func(err error) {
		mu.Lock()
		reported++
		mu.Unlock()
	})
	time.Sleep(80 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if reported != 0 {
		t.Fatalf("healthy polls reported %d times, want 0", reported)
	}
	cancel()
}

func waitForReported(t *testing.T, mu *sync.Mutex, got *[]error, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(*got)
		mu.Unlock()
		if n >= want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("回调迟迟未到：要 %d 次，实际 %v", want, *got)
}
