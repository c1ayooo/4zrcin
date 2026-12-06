package settings

// The instance red lines (docs/upstream-backlog.md #12): command patterns
// that may never execute (or must ask), domains that may never be reached,
// and the default-allow infrastructure list. They are the console's own
// section of settings.json — the harness file is the model configuration and
// never sees them — and they ride every turn as the node's GlobalFence
// extension, so a saved list fences a live session on its next round.
//
// Validation lives in internal/scope (the same package that turns the config
// into the wire payload), so the write path cannot diverge from what the node
// parses.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/scope"
)

// errTexts flattens scope.FieldErrors into one error: the settings API reports
// fence problems as a single message line, field paths included.
func errTexts(what string, errs []scope.FieldError) error {
	parts := make([]string, 0, len(errs))
	for _, e := range errs {
		parts = append(parts, e.Error())
	}
	return errors.New(what + "未保存：" + strings.Join(parts, "；"))
}

// Fence returns the stored red lines. ok is false for the unconfigured
// instance: the state where no GlobalFence extension rides a turn.
func (s *Store) Fence() (scope.FenceConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.Fence == nil {
		return scope.FenceConfig{}, false
	}
	return *s.f.Fence, true
}

// SetFence validates and persists the red lines to settings.json, preserving
// every other section (writeMu is shared with Save/SetRoute/SetRuntime: all
// four rewrite the same file).
func (s *Store) SetFence(in scope.FenceConfig) error {
	if errs := scope.ValidateFence(in); len(errs) > 0 {
		return errTexts("实例红线", errs)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.Fence = &in
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.mu.Unlock()
	return nil
}
