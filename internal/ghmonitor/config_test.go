package ghmonitor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/github"
)

func validQuery(id string) github.Query {
	return github.Query{ID: id, Name: "密钥", Syntax: "ghp_ OR api_key", Kind: github.KindCode, Limit: 20}
}

func TestConfigValidationAndAtomicSave(t *testing.T) {
	root := t.TempDir()
	cfg, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("missing file should be a default config: %v", err)
	}
	if cfg.Enabled || cfg.IntervalMinutes != 60 || len(cfg.Queries) != 0 {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	cases := []struct {
		name string
		edit func(*Config)
	}{
		{"interval too small", func(c *Config) { c.IntervalMinutes = 4 }},
		{"interval too large", func(c *Config) { c.IntervalMinutes = 1441 }},
		{"empty name", func(c *Config) { q := validQuery("q1"); q.Name = "  "; c.Queries = []github.Query{q} }},
		{"newline syntax", func(c *Config) { q := validQuery("q1"); q.Syntax = "a\nb"; c.Queries = []github.Query{q} }},
		{"NUL syntax", func(c *Config) { q := validQuery("q1"); q.Syntax = "a\x00b"; c.Queries = []github.Query{q} }},
		{"long syntax", func(c *Config) {
			q := validQuery("q1")
			q.Syntax = strings.Repeat("x", 257)
			c.Queries = []github.Query{q}
		}},
		{"unknown kind", func(c *Config) { q := validQuery("q1"); q.Kind = "gists"; c.Queries = []github.Query{q} }},
		{"zero limit", func(c *Config) { q := validQuery("q1"); q.Limit = 0; c.Queries = []github.Query{q} }},
		{"limit too large", func(c *Config) { q := validQuery("q1"); q.Limit = 101; c.Queries = []github.Query{q} }},
		{"too many queries", func(c *Config) {
			for i := 0; i < maxQueries+1; i++ {
				c.Queries = append(c.Queries, validQuery(string(rune('a'+i))+strings.Repeat("x", i)))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next := DefaultConfig()
			tc.edit(&next)
			if err := SaveConfig(t.TempDir(), next); err == nil {
				t.Fatal("invalid config must be rejected")
			}
		})
	}

	cfg.Enabled = true
	cfg.IntervalMinutes = 15
	cfg.Queries = []github.Query{validQuery("q1")}
	if err := SaveConfig(root, cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
	info, err := os.Stat(filepath.Join(root, ConfigFileName))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
	}
	got, err := LoadConfig(root)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !got.Enabled || got.IntervalMinutes != 15 || len(got.Queries) != 1 || got.Queries[0].ID != "q1" {
		t.Fatalf("round trip failed: %+v", got)
	}
}
