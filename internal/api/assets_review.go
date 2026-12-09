package api

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/c1ayooo/4zassets/model"
	"github.com/chainreactors/cyber/exts/4zfence/globalfence"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// scopeAction mirrors the operator's per-row verdict vocabulary
// (internal/scope: record/review/block).
type scopeAction string

const (
	scopeRecord scopeAction = "record"
	scopeReview scopeAction = "review"
	scopeBlock  scopeAction = "block"
)

// scopeDecision is one entity's review outcome with the rule that produced
// it; the register response carries these verbatim so the operator sees what
// was checked, hit and recorded.
type scopeDecision struct {
	Type   model.Type  `json:"type"`
	Key    string      `json:"key"`
	Action scopeAction `json:"verdict"`
	Rule   string      `json:"rule,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

var (
	// errScopeBlock and errScopeReview abort the store's chain walk; the
	// caller tells them apart to answer 403 vs 202.
	errScopeBlock       = errors.New("范围规则拦截")
	errScopeNeedsReview = errors.New("范围规则转人工")
)

// assetReview is the configured check surface for one registration: which
// rule sets are armed and the decisions collected during the walk.
type assetReview struct {
	checked   []string // which surfaces were configured ("scope", "fence")
	decisions []scopeDecision
	scopeSet  *scoperules.Set
	fenceSet  *globalfence.Set
}

// newAssetRegisterAdmit builds Register's callback — the one scope-review
// implementation (a previous draft duplicate drifted from this and was
// removed in review-assets). confirm=true is the operator's second click:
// review verdicts are endorsed by that click — recorded as endorsed rows, a
// verdict is a decision that leaves a trace — and only blocks still reject.
// The walk is parent-first (the store calls roots before leaves), so a
// rejected parent rejects the whole chain — the store's own contract.
func newAssetRegisterAdmit(review *assetReview, confirm bool, recorded, pending, rejected *[]scopeDecision) func(model.Entity) error {
	return func(e model.Entity) error {
		d, act := review.judge(e)
		switch act {
		case scopeRecord:
			*recorded = append(*recorded, d)
			return nil
		case scopeReview:
			if confirm {
				// The operator re-sent this registration after seeing the
				// pending list; the review verdict is endorsed, and the
				// endorsement leaves a trace in the recorded list.
				*recorded = append(*recorded, d)
				return nil
			}
			*pending = append(*pending, d)
			return fmt.Errorf("%w：%s %s（%s）", errScopeNeedsReview, e.Type(), e.Key(), d.Rule)
		case scopeBlock:
			*rejected = append(*rejected, d)
			return fmt.Errorf("%w：%s %s（%s）", errScopeBlock, e.Type(), e.Key(), d.Rule)
		}
		return nil
	}
}

// newAssetReview collects the armed surfaces. An unconfigured project arms
// nothing: registration then runs without this review, and the response's
// checked list says so honestly.
func (s *Server) newAssetReview() *assetReview {
	// checked starts as an empty array, not nil: an unconfigured project's
	// answer must say "we checked nothing" with [] — JSON null reads as a
	// broken field, not an honest empty list.
	review := &assetReview{checked: []string{}}
	if row, ok := s.Store.ScopeRules(); ok && row.Set.Enabled {
		review.checked = append(review.checked, "scope")
		review.scopeSet = &row.Set
	}
	if s.FenceSet != nil {
		if set := s.FenceSet(); set != nil && set.EnabledDomains {
			review.checked = append(review.checked, "fence")
			review.fenceSet = set
		}
	}
	return review
}

// judge reviews one entity of the chain. Only configured rows decide:
// a scope verdict that missed every row is the operator's business in the
// post-hoc audit, not a registration gate — the platform never hard-blocks
// what the rules did not name (AGENTS.md). The red lines are absolute: a
// DomainHit rejects regardless of any action column.
func (r *assetReview) judge(e model.Entity) (scopeDecision, scopeAction) {
	host := entityHost(e)
	decision := scopeDecision{Type: e.Type(), Key: e.Key()}
	if host == "" {
		return decision, ""
	}
	if r.fenceSet != nil {
		if rule, hit := r.fenceSet.DomainHit(host); hit {
			decision.Action = scopeBlock
			decision.Rule = rule.ID
			// 判定原文带规则 id（assets-s4 条 3）：scope 规则的 Reason 自带
			// id，红线过去只写「实例红线」——403 摘要里操作员看不到撞了
			// 哪条红线。
			decision.Reason = fmt.Sprintf("实例红线 %s", rule.ID)
			return decision, scopeBlock
		}
	}
	if r.scopeSet != nil {
		// Host-form judging is the register-time form: candidates are hosts,
		// not requests, so there is no method/path to match beyond the host.
		if v, ok := r.scopeSet.JudgeConnect("https://" + host); ok && !v.DefaultMissed {
			decision.Action = scopeAction(v.Action)
			decision.Rule = v.RuleID
			decision.Reason = v.Reason
			return decision, decision.Action
		}
	}
	return decision, ""
}

// entityHost extracts the network identity a rule can match: hosts carry
// their own name/address, services and endpoints the origin host, apps ride
// their owning service and add no identity of their own.
func entityHost(e model.Entity) string {
	switch t := e.(type) {
	case *model.RootDomain:
		return t.Domain()
	case *model.Subdomain:
		return t.Domain()
	case *model.IP:
		return t.Addr()
	case *model.Service:
		if t.Kind() == model.ServiceHTTP {
			return requestHostOf(t.URL())
		}
		if t.Domain() != "" {
			return t.Domain()
		}
		return t.IPAddr()
	case *model.Endpoint:
		return requestHostOf(t.Origin())
	}
	return ""
}

// requestHostOf reads the host out of a URL string; an unparseable URL has
// no host to judge.
func requestHostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(u.Hostname(), ".")
}
