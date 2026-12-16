package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 复现：旧版本的设置文件里只有 interval_hours（小时），换成分钟之后不能把它
// 读成 0（关闭）：旧值按小时*60 生效；重新保存后只写 interval_minutes。
func TestLegacyIntervalHoursIsReadAsMinutesAndNotRewritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	legacy := map[string]any{
		"rule_source": map[string]any{"repo": "acme/rules", "ref": "main", "interval_hours": 6},
		"kb_source":   map[string]any{"repo": "acme/kb", "ref": "main", "interval_hours": 0},
	}
	data, _ := json.Marshal(legacy)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := s.RuleSource(); got.IntervalMinutes != 360 {
		t.Fatalf("legacy 6 hours should read as 360 minutes: %+v", got)
	}
	if got := s.KBSource(); got.IntervalMinutes != 0 {
		t.Fatalf("legacy 0 hours should read as off: %+v", got)
	}
	// Saving writes interval_minutes and drops interval_hours.
	if err := s.SetRuleSource(RuleSourceInput{Repo: "acme/rules", Ref: "main", IntervalMinutes: 30}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if !strings.Contains(string(raw), `"interval_minutes": 30`) || strings.Contains(string(raw), "interval_hours") {
		t.Fatalf("saved file should carry minutes only: %s", raw)
	}
	reloaded, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := reloaded.RuleSource(); got.IntervalMinutes != 30 {
		t.Fatalf("reloaded minutes = %d", got.IntervalMinutes)
	}
}
