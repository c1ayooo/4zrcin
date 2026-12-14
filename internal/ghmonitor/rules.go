// Detection rules as instance data: the embedded set is the seed, and the
// console edits the seeded copy in the data directory. Every rule is visible
// and editable, so an operator can add their own patterns or narrow a noisy
// one without rebuilding the binary.
package ghmonitor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/c1ayooo/4zops/github"
)

const (
	// RulesFileName sits in GitHubDir next to state.json.
	RulesFileName = "rules.json"

	rulesVersion       = 1
	maxRules           = 500
	maxRuleNameBytes   = 120
	maxRulePatternSize = 4096
)

var (
	// ErrRuleNotFound separates a stale console row from a bad request.
	ErrRuleNotFound = errors.New("规则不存在")

	reRuleID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
)

// RuleEntry is one rule plus its enable switch. The embedded fields keep the
// persisted shape flat, so the file reads like the builtin rules.json.
type RuleEntry struct {
	github.Rule
	Enabled bool `json:"enabled"`
}

// RuleSet is the whole editable rule list.
type RuleSet struct {
	Version     int         `json:"version"`
	BuiltinHash string      `json:"builtin_hash"`
	Rules       []RuleEntry `json:"rules"`
}

func rulesPath(dataDir string) string {
	return filepath.Join(dataDir, GitHubDir, RulesFileName)
}

// BuiltinRuleHash fingerprints the embedded set. It is short on purpose: it
// only answers "did the binary's rule set move since this copy was seeded".
func BuiltinRuleHash() string {
	data, err := json.Marshal(github.BuiltinRules())
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func builtinRuleSet() RuleSet {
	rules := github.BuiltinRules()
	entries := make([]RuleEntry, 0, len(rules))
	for _, rule := range rules {
		entries = append(entries, RuleEntry{Rule: rule, Enabled: true})
	}
	return RuleSet{Version: rulesVersion, BuiltinHash: BuiltinRuleHash(), Rules: entries}
}

// LoadRules reads the instance rule file. A missing file is seeded from the
// embedded set once; a broken file is an error the console shows instead of
// silently falling back to the builtin rules.
func LoadRules(dataDir string) (*RuleSet, error) {
	data, err := os.ReadFile(rulesPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		seeded := builtinRuleSet()
		if err := SaveRules(dataDir, &seeded); err != nil {
			return nil, err
		}
		return &seeded, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 GitHub 检测规则失败：%w", err)
	}
	var set RuleSet
	if err := json.Unmarshal(data, &set); err != nil {
		return nil, fmt.Errorf("GitHub 检测规则不是合法 JSON：%w", err)
	}
	if err := set.Validate(); err != nil {
		return nil, err
	}
	return &set, nil
}

// SaveRules validates and writes the rule file at 0600.
func SaveRules(dataDir string, set *RuleSet) error {
	if err := set.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(set, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 GitHub 检测规则失败：%w", err)
	}
	return writeFileAtomic(rulesPath(dataDir), append(data, '\n'), 0o600)
}

// Validate checks the file as a whole: one supported version, bounded size,
// unique ids and each rule individually.
func (s RuleSet) Validate() error {
	if s.Version != rulesVersion {
		return fmt.Errorf("不支持的规则文件版本 %d", s.Version)
	}
	if len(s.Rules) > maxRules {
		return fmt.Errorf("规则最多 %d 条", maxRules)
	}
	seen := make(map[string]struct{}, len(s.Rules))
	for _, entry := range s.Rules {
		if err := entry.Validate(); err != nil {
			return err
		}
		if _, ok := seen[entry.ID]; ok {
			return fmt.Errorf("规则 ID 重复：%s", entry.ID)
		}
		seen[entry.ID] = struct{}{}
	}
	return nil
}

// Validate checks one rule. The pattern must compile now: the monitor would
// otherwise fail on the next pass, far from the console that saved it.
func (r RuleEntry) Validate() error {
	if !reRuleID.MatchString(r.ID) {
		return fmt.Errorf("规则 ID 无效：%q（小写字母或数字开头，只含小写字母、数字、点、下划线和短横线，最长 64）", r.ID)
	}
	name := strings.TrimSpace(r.Name)
	if name == "" || len(name) > maxRuleNameBytes {
		return fmt.Errorf("规则 %s 的名称不能为空且不能超过 %d 字节", r.ID, maxRuleNameBytes)
	}
	switch r.Category {
	case github.CategoryCredential, github.CategoryAsset, github.CategoryKeyword:
	default:
		return fmt.Errorf("规则 %s 的类别 %q 无效", r.ID, r.Category)
	}
	switch r.Severity {
	case "critical", "high", "medium", "low":
	default:
		return fmt.Errorf("规则 %s 的级别 %q 无效", r.ID, r.Severity)
	}
	if strings.TrimSpace(r.Pattern) == "" || len(r.Pattern) > maxRulePatternSize {
		return fmt.Errorf("规则 %s 的正则不能为空且不能超过 %d 字节", r.ID, maxRulePatternSize)
	}
	if strings.ContainsRune(r.Pattern, 0) {
		return fmt.Errorf("规则 %s 的正则不能含 NUL", r.ID)
	}
	if _, err := regexp.Compile(r.Pattern); err != nil {
		return fmt.Errorf("规则 %s 的正则无效：%w", r.ID, err)
	}
	if r.Entropy < 0 || r.Entropy > 8 {
		return fmt.Errorf("规则 %s 的熵阈值必须在 0..8 之间", r.ID)
	}
	return nil
}

// TestRule compiles a draft rule and runs it against operator-supplied text.
// Nothing is saved, so a broken draft never reaches the monitor.
func TestRule(pattern string, entropy float64, text string) ([]github.Secret, error) {
	rule := RuleEntry{
		Rule: github.Rule{
			ID: "draft", Name: "草稿", Category: github.CategoryCredential,
			Severity: "medium", Pattern: pattern, Entropy: entropy,
		},
		Enabled: true,
	}
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	return github.Detect([]github.Rule{rule.Rule}, text), nil
}

func cloneRuleSet(in *RuleSet) RuleSet {
	out := RuleSet{Version: in.Version, BuiltinHash: in.BuiltinHash}
	out.Rules = append([]RuleEntry(nil), in.Rules...)
	return out
}

// Rules returns a copy of the instance rule list for the console.
func (s *Service) Rules() (RuleSet, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return RuleSet{}, s.rulesErr
	}
	return cloneRuleSet(s.rules), nil
}

// EffectiveRules projects the enabled rules the monitor runs with. The rule
// order is the file order, which is also the reporting order when two rules
// match the same span.
func (s *Service) EffectiveRules() ([]github.Rule, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return nil, s.rulesErr
	}
	out := make([]github.Rule, 0, len(s.rules.Rules))
	for _, entry := range s.rules.Rules {
		if entry.Enabled {
			out = append(out, entry.Rule)
		}
	}
	return out, nil
}

// RulesError reports why the rule file could not be loaded, empty when fine.
func (s *Service) RulesError() string {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr == nil {
		return ""
	}
	return s.rulesErr.Error()
}

// CreateRule appends a new rule. The id is the caller's choice and must not
// already exist.
func (s *Service) CreateRule(in RuleEntry) (RuleEntry, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return RuleEntry{}, s.rulesErr
	}
	entry := normalizeRuleEntry(in)
	if err := entry.Validate(); err != nil {
		return RuleEntry{}, err
	}
	next := cloneRuleSet(s.rules)
	for _, old := range next.Rules {
		if old.ID == entry.ID {
			return RuleEntry{}, fmt.Errorf("规则 ID %s 已存在", entry.ID)
		}
	}
	if len(next.Rules) >= maxRules {
		return RuleEntry{}, fmt.Errorf("规则最多 %d 条", maxRules)
	}
	next.Rules = append(next.Rules, entry)
	if err := s.saveRulesLocked(next); err != nil {
		return RuleEntry{}, err
	}
	return entry, nil
}

// UpdateRule replaces one rule. The id is fixed by the URL, so a rename is a
// delete plus a create, not an accidental split of one rule into two.
func (s *Service) UpdateRule(id string, in RuleEntry) (RuleEntry, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return RuleEntry{}, s.rulesErr
	}
	next := cloneRuleSet(s.rules)
	idx := -1
	for i, old := range next.Rules {
		if old.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return RuleEntry{}, ErrRuleNotFound
	}
	entry := normalizeRuleEntry(in)
	entry.ID = id
	if err := entry.Validate(); err != nil {
		return RuleEntry{}, err
	}
	next.Rules[idx] = entry
	if err := s.saveRulesLocked(next); err != nil {
		return RuleEntry{}, err
	}
	return entry, nil
}

// DeleteRule drops one rule. Disabling is preferred for a builtin rule that
// is merely noisy; deleting is for rules that should not come back.
func (s *Service) DeleteRule(id string) error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return s.rulesErr
	}
	next := cloneRuleSet(s.rules)
	idx := -1
	for i, old := range next.Rules {
		if old.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ErrRuleNotFound
	}
	next.Rules = append(next.Rules[:idx], next.Rules[idx+1:]...)
	return s.saveRulesLocked(next)
}

// SetRuleEnabled toggles one rule without touching its pattern.
func (s *Service) SetRuleEnabled(id string, enabled bool) (RuleEntry, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return RuleEntry{}, s.rulesErr
	}
	next := cloneRuleSet(s.rules)
	idx := -1
	for i, old := range next.Rules {
		if old.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return RuleEntry{}, ErrRuleNotFound
	}
	next.Rules[idx].Enabled = enabled
	if err := s.saveRulesLocked(next); err != nil {
		return RuleEntry{}, err
	}
	return next.Rules[idx], nil
}

// RestoreBuiltinRules replaces the whole file with the embedded set. Edits are
// dropped; the console confirms before calling this.
func (s *Service) RestoreBuiltinRules() error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	next := builtinRuleSet()
	return s.saveRulesLocked(next)
}

// SyncBuiltinRules appends embedded rules whose ids are missing, keeping the
// operator's edits and order. It returns how many were added.
func (s *Service) SyncBuiltinRules() (int, error) {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return 0, s.rulesErr
	}
	next := cloneRuleSet(s.rules)
	have := make(map[string]struct{}, len(next.Rules))
	for _, entry := range next.Rules {
		have[entry.ID] = struct{}{}
	}
	added := 0
	for _, entry := range builtinRuleSet().Rules {
		if _, ok := have[entry.ID]; ok {
			continue
		}
		next.Rules = append(next.Rules, entry)
		added++
	}
	next.BuiltinHash = BuiltinRuleHash()
	if err := s.saveRulesLocked(next); err != nil {
		return 0, err
	}
	return added, nil
}

// BuiltinChanged reports whether the binary's embedded rules moved since this
// copy was seeded or last synced.
func (s *Service) BuiltinChanged() bool {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()
	if s.rulesErr != nil {
		return false
	}
	return s.rules.BuiltinHash != BuiltinRuleHash()
}

func (s *Service) saveRulesLocked(next RuleSet) error {
	if err := SaveRules(s.dataDir, &next); err != nil {
		return err
	}
	s.rules = &next
	return nil
}

func normalizeRuleEntry(in RuleEntry) RuleEntry {
	out := in
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Category = strings.TrimSpace(out.Category)
	out.Severity = strings.TrimSpace(out.Severity)
	return out
}
