// The GitHub knowledge source (docs/kb.md): where the instance's synced world
// knowledge comes from. It is an instance setting, not a harness section — the
// harness never sees it — so it lives in the same settings.json as the console's
// other runtime knobs. It is independent of the rule source: the two libraries
// have different repositories, layouts and consumers.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Defaults for a store that has never saved a knowledge source.
const (
	DefaultKBSourceRepo            = "c1ayooo/templates"
	DefaultKBSourceRef             = "master"
	DefaultKBSourceIntervalMinutes = DefaultSyncIntervalMinutes
)

var (
	kbSourceRepoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	kbSourceRefPattern  = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// KBSource is the stored knowledge source. A nil section means the defaults
// above; a saved section uses its own values, and IntervalMinutes 0 is the
// operator's explicit "off". A legacy interval_hours is read as minutes once.
type KBSource struct {
	Repo string `json:"repo,omitempty"`
	Ref  string `json:"ref,omitempty"`
	// Token authenticates private repositories. Write-only: the view only
	// reports whether one is set; it never enters logs or API bodies.
	Token string `json:"token,omitempty"`
	// Proxy is the sync's dedicated egress. Empty means the process
	// environment's proxy settings, else direct.
	Proxy string `json:"proxy,omitempty"`
	// IntervalMinutes is the automatic check cadence; 0 is the operator's
	// explicit "off".
	IntervalMinutes int `json:"interval_minutes"`
	// LegacyIntervalHours reads a file saved before intervals were minutes.
	// The effective value is hours*60; saves never write this field again.
	LegacyIntervalHours *int `json:"interval_hours,omitempty"`
}

// KBSourceInput is one console save. An empty Token keeps the stored one;
// ClearToken removes it. Proxy follows the masked-credential convention.
type KBSourceInput struct {
	Repo       string `json:"repo"`
	Ref        string `json:"ref"`
	Token      string `json:"token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	// IntervalMinutes is the automatic check cadence; 0 is the operator's
	// explicit "off".
	IntervalMinutes int `json:"interval_minutes"`
}

// KBSourceView is the API shape: the token is never echoed, only whether one is
// stored; the proxy's credentials are masked.
type KBSourceView struct {
	Repo     string `json:"repo"`
	Ref      string `json:"ref"`
	TokenSet bool   `json:"token_set"`
	Proxy    string `json:"proxy,omitempty"`
	// IntervalMinutes is the automatic check cadence; 0 is the operator's
	// explicit "off".
	IntervalMinutes int `json:"interval_minutes"`
}

// KBSource returns the effective settings with defaults applied.
func (s *Store) KBSource() KBSource {
	s.mu.RLock()
	stored := s.f.KBSource
	s.mu.RUnlock()
	out := KBSource{Repo: DefaultKBSourceRepo, Ref: DefaultKBSourceRef, IntervalMinutes: DefaultKBSourceIntervalMinutes}
	if stored == nil {
		return out
	}
	out.Repo, out.Ref, out.Token, out.Proxy = stored.Repo, stored.Ref, stored.Token, stored.Proxy
	if strings.TrimSpace(out.Repo) == "" {
		out.Repo = DefaultKBSourceRepo
	}
	if strings.TrimSpace(out.Ref) == "" {
		out.Ref = DefaultKBSourceRef
	}
	out.IntervalMinutes = syncIntervalMinutes(stored.IntervalMinutes, stored.LegacyIntervalHours)
	return out
}

// KBSourceView is the console's read of the knowledge source.
func (s *Store) KBSourceView() KBSourceView {
	ks := s.KBSource()
	return KBSourceView{
		Repo:            ks.Repo,
		Ref:             ks.Ref,
		TokenSet:        strings.TrimSpace(ks.Token) != "",
		Proxy:           MaskProxyCredentials(ks.Proxy),
		IntervalMinutes: ks.IntervalMinutes,
	}
}

// ValidateKBSource rejects a save the sync cannot honour before anything is
// written. The token has no shape to check; the proxy is validated by
// ApplyProxyUpdate in SetKBSource, which also keeps masked credentials.
func ValidateKBSource(in KBSourceInput) error {
	repo := strings.TrimSpace(in.Repo)
	if !kbSourceRepoPattern.MatchString(repo) {
		return fmt.Errorf("仓库必须是 owner/repo 形态：%q", in.Repo)
	}
	ref := strings.TrimSpace(in.Ref)
	if ref == "" || !kbSourceRefPattern.MatchString(ref) || strings.HasPrefix(ref, "/") ||
		strings.HasSuffix(ref, "/") || strings.Contains(ref, "..") {
		return fmt.Errorf("分支或标签不合法：%q", in.Ref)
	}
	if in.IntervalMinutes < 0 || in.IntervalMinutes > MaxSyncIntervalMinutes {
		return fmt.Errorf("自动检查间隔必须在 0..%d 分钟之间（0 为关闭）", MaxSyncIntervalMinutes)
	}
	return nil
}

// SetKBSource validates and persists the knowledge source, preserving every
// other section. An empty token keeps the stored one; ClearToken removes it.
func (s *Store) SetKBSource(in KBSourceInput) error {
	// An omitted ref is the default branch: the console has no branch field.
	if in.Ref = strings.TrimSpace(in.Ref); in.Ref == "" {
		in.Ref = DefaultKBSourceRef
	}
	if err := ValidateKBSource(in); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	f := s.f
	stored := s.f.KBSource
	s.mu.RUnlock()

	token := strings.TrimSpace(in.Token)
	if in.ClearToken {
		token = ""
	} else if token == "" && stored != nil {
		token = stored.Token
	}
	storedProxy := ""
	if stored != nil {
		storedProxy = stored.Proxy
	}
	proxy, err := ApplyProxyUpdate(storedProxy, in.Proxy)
	if err != nil {
		return err
	}
	f.KBSource = &KBSource{
		Repo:            strings.TrimSpace(in.Repo),
		Ref:             strings.TrimSpace(in.Ref),
		Token:           token,
		Proxy:           proxy,
		IntervalMinutes: in.IntervalMinutes,
	}
	f.migrateSyncIntervals()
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

// KBSourceInterval is the automatic check cadence as a duration. Kept here so
// the wiring reads one helper instead of repeating the hour conversion.
func (s *Store) KBSourceInterval() time.Duration {
	return time.Duration(s.KBSource().IntervalMinutes) * time.Minute
}
