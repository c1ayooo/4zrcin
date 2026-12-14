package main

import (
	"context"
	"errors"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/host"
)

// A stop signal that arrives while the local host is still starting must end
// zrcin as a stop. This predicate is what keeps that case out of the failure
// branch, which exited with status 1 and logged the cancellation as a host
// failure ("本机宿主: context canceled").
func TestStartInterrupted(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"stop signal during the readiness wait", canceled, context.Canceled, true},
		{"host not ready, nobody stopped zrcin", context.Background(), host.ErrNotReady, false},
		{"a launch failure with nobody stopping zrcin", context.Background(), errors.New("本地宿主启动失败：permission denied"), false},
		// A real failure that only raced the signal is still reported as that failure.
		{"readiness failure racing the stop signal", canceled, errors.New("本地宿主没就绪：模型不可用"), false},
	}
	for _, c := range cases {
		if got := startInterrupted(c.ctx, c.err); got != c.want {
			t.Errorf("%s: startInterrupted = %v, want %v", c.name, got, c.want)
		}
	}
}
