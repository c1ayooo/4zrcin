package settings

// 旁路提问次数（docs/04-unified-console.md「旁路提问」）：实例设置的一项，
// 存 settings.json 的 side_question 段。粒度是每个执行 run（每次派发）一个
// 预算，续跑或重试是新预算；0 表示关闭；缺省（段未配置）是默认 10——这是
// 成本停手线，不是判定：超过之后接口拒绝，不影响主线。预算只有一个主人：
// 外壳计数与扣减，引擎接缝无状态。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultSideQuestionQuota is the factory default per execution run.
const DefaultSideQuestionQuota = 10

// MaxSideQuestionQuota caps one save: a typo must not hand out unbounded
// model calls.
const MaxSideQuestionQuota = 10000

// SideQuestionSettings is the console's own settings.json section.
type SideQuestionSettings struct {
	PerSessionQuota int `json:"per_session_quota"`
}

// SideQuestionQuota reads the effective per-session quota. The section being
// absent is the factory default (10), not "closed": closing is an explicit 0.
func (s *Store) SideQuestionQuota() int {
	if s == nil {
		return DefaultSideQuestionQuota
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.SideQuestion == nil {
		return DefaultSideQuestionQuota
	}
	return s.f.SideQuestion.PerSessionQuota
}

// ValidateSideQuestionQuota rejects values the console must not persist.
func (s *Store) ValidateSideQuestionQuota(quota int) error {
	if quota < 0 {
		return fmt.Errorf("旁路提问次数不能为负数（0 表示关闭）")
	}
	if quota > MaxSideQuestionQuota {
		return fmt.Errorf("旁路提问次数不能超过 %d", MaxSideQuestionQuota)
	}
	return nil
}

// SetSideQuestionQuota persists the quota, preserving every other section.
func (s *Store) SetSideQuestionQuota(quota int) error {
	if err := s.ValidateSideQuestionQuota(quota); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.SideQuestion = &SideQuestionSettings{PerSessionQuota: quota}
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
