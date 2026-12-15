// The GitHub rule source (docs/rules.md): where the instance's synced rules
// come from. It is an instance setting, not a harness section — the harness
// never sees it — so it lives in the same settings.json as the console's other
// runtime knobs.
package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Defaults for a store that has never saved a rule source.
const (
	DefaultRuleSourceRepo            = "c1ayooo/templates"
	DefaultRuleSourceRef             = "master"
	DefaultRuleSourceIntervalMinutes = DefaultSyncIntervalMinutes
)

var (
	ruleSourceRepoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	ruleSourceRefPattern  = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// RuleSource is the stored rule source. A nil section means the defaults
// above; a saved section uses its own values, and IntervalMinutes 0 is the
// operator's explicit "off". A legacy interval_hours is read as minutes once.
type RuleSource struct {
	Repo string `json:"repo,omitempty"`
	Ref  string `json:"ref,omitempty"`
	// Token authenticates private repositories. It is write-only: the view
	// only reports whether one is set, and it never enters logs or API bodies.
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

// RuleSourceInput is one console save. An empty Token keeps the stored one;
// ClearToken removes it. Proxy follows the masked-credential convention: a
// mask sent back keeps the stored credentials.
type RuleSourceInput struct {
	Repo       string `json:"repo"`
	Ref        string `json:"ref"`
	Token      string `json:"token,omitempty"`
	ClearToken bool   `json:"clear_token,omitempty"`
	Proxy      string `json:"proxy,omitempty"`
	// IntervalMinutes is the automatic check cadence; 0 is the operator's
	// explicit "off".
	IntervalMinutes int `json:"interval_minutes"`
}

// RuleSourceView is the API shape: the token is never echoed, only whether one
// is stored; the proxy's credentials are masked.
type RuleSourceView struct {
	Repo     string `json:"repo"`
	Ref      string `json:"ref"`
	TokenSet bool   `json:"token_set"`
	Proxy    string `json:"proxy,omitempty"`
	// IntervalMinutes is the automatic check cadence; 0 is the operator's
	// explicit "off".
	IntervalMinutes int `json:"interval_minutes"`
}

// RuleSource returns the effective settings with defaults applied. A stored
// section always has a repo and a ref (the save validates them); the fallbacks
// here only cover a hand-edited file.
func (s *Store) RuleSource() RuleSource {
	s.mu.RLock()
	stored := s.f.RuleSource
	s.mu.RUnlock()
	out := RuleSource{Repo: DefaultRuleSourceRepo, Ref: DefaultRuleSourceRef, IntervalMinutes: DefaultRuleSourceIntervalMinutes}
	if stored == nil {
		return out
	}
	out.Repo, out.Ref, out.Token, out.Proxy = stored.Repo, stored.Ref, stored.Token, stored.Proxy
	if strings.TrimSpace(out.Repo) == "" {
		out.Repo = DefaultRuleSourceRepo
	}
	if strings.TrimSpace(out.Ref) == "" {
		out.Ref = DefaultRuleSourceRef
	}
	out.IntervalMinutes = syncIntervalMinutes(stored.IntervalMinutes, stored.LegacyIntervalHours)
	return out
}

// RuleSourceView is the console's read of the rule source.
func (s *Store) RuleSourceView() RuleSourceView {
	rs := s.RuleSource()
	return RuleSourceView{
		Repo:            rs.Repo,
		Ref:             rs.Ref,
		TokenSet:        strings.TrimSpace(rs.Token) != "",
		Proxy:           MaskProxyCredentials(rs.Proxy),
		IntervalMinutes: rs.IntervalMinutes,
	}
}

// ValidateRuleSource rejects a save the sync cannot honour before anything is
// written. The token has no shape to check; the proxy is validated by
// ApplyProxyUpdate in SetRuleSource, which also knows how to keep masked
// credentials.
func ValidateRuleSource(in RuleSourceInput) error {
	repo := strings.TrimSpace(in.Repo)
	if !ruleSourceRepoPattern.MatchString(repo) {
		return fmt.Errorf("仓库必须是 owner/repo 形态：%q", in.Repo)
	}
	ref := strings.TrimSpace(in.Ref)
	if ref == "" || !ruleSourceRefPattern.MatchString(ref) || strings.HasPrefix(ref, "/") ||
		strings.HasSuffix(ref, "/") || strings.Contains(ref, "..") {
		return fmt.Errorf("分支或标签不合法：%q", in.Ref)
	}
	if in.IntervalMinutes < 0 || in.IntervalMinutes > MaxSyncIntervalMinutes {
		return fmt.Errorf("自动检查间隔必须在 0..%d 分钟之间（0 为关闭）", MaxSyncIntervalMinutes)
	}
	return nil
}

// SetRuleSource validates and persists the rule source, preserving the model
// and route sections. The token merges like the other write-only secrets: an
// empty input keeps the stored token, ClearToken removes it. It persists to the
// legacy settings.json the same way SetRuntime does — the harness file is the
// model configuration, not the console's section store.
func (s *Store) SetRuleSource(in RuleSourceInput) error {
	// An omitted ref is the default branch: the console has no branch field.
	if in.Ref = strings.TrimSpace(in.Ref); in.Ref == "" {
		in.Ref = DefaultRuleSourceRef
	}
	if err := ValidateRuleSource(in); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	s.mu.RLock()
	f := s.f
	stored := s.f.RuleSource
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
	f.RuleSource = &RuleSource{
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

// instanceOperatorActionsFile is the instance-level audit line for operator
// actions nothing else records durably — first entry: the rule source sync.
const instanceOperatorActionsFile = "operator-actions.jsonl"

// instanceAction is one line of that file. By is always "operator": the
// instance surface has no session actor to attribute beyond the login.
type instanceAction struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	By     string    `json:"by"`
	Note   string    `json:"note,omitempty"`
}

var instanceActionMu sync.Mutex

// RecordOperatorAction appends one instance-level operator action line and
// syncs it, returning the write error: an audit that can fail silently is not
// an audit. The caller answers the request with the failure after the side
// effect has already happened — the same honesty the project-level recorder
// keeps (「动作已生效，但操作员审计写入失败」).
func RecordOperatorAction(dataDir, action, note string) error {
	if strings.TrimSpace(dataDir) == "" {
		return fmt.Errorf("没有实例数据目录：操作员审计无法落盘")
	}
	line, err := json.Marshal(instanceAction{At: time.Now(), Action: action, By: "operator", Note: note})
	if err != nil {
		return err
	}
	line = append(line, '\n')
	instanceActionMu.Lock()
	defer instanceActionMu.Unlock()
	path := filepath.Join(dataDir, instanceOperatorActionsFile)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Write(line); err != nil {
		return err
	}
	return f.Sync()
}
