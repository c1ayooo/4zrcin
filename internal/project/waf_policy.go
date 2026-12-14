package project

// 4z fork-owned. The engagement's WAF identification policy
// (4zcontrol/wafpolicy): the field is one entry in project.go's Manifest; its
// validated read, its verbatim read and its persisted write are here.

import "github.com/c1ayooo/4zcontrol/wafpolicy"

// WafPolicyOf returns a detached copy of the engagement's WAF identification
// policy, or nil when none is configured. A stored policy that fails its own
// validation is reported through err: a hand-edited typo must not silently
// become "no fence", but it must not stop the event loop either — the caller
// logs it and judges nothing.
func (p *Project) WafPolicyOf() (*wafpolicy.Config, error) {
	p.mu.RLock()
	cfg := p.WafPolicy
	p.mu.RUnlock()
	if cfg == nil {
		return nil, nil
	}
	if _, err := wafpolicy.Validate(*cfg); err != nil {
		return nil, err
	}
	return cloneWafPolicy(cfg), nil
}

// WafPolicyConfig is the stored policy as the manifest holds it, without
// re-validating: the settings route returns it for the console to edit, so the
// console shows what is stored even when a hand-edited value does not validate.
func (p *Project) WafPolicyConfig() *wafpolicy.Config {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.WafPolicy == nil {
		return nil
	}
	return cloneWafPolicy(p.WafPolicy)
}

// SetWafPolicy persists the engagement's WAF identification policy; nil clears
// it. The caller (the settings route) has already run wafpolicy.Validate — a
// 400 keeps the previous policy untouched, so this setter only persists what
// passed. A failed write rolls the field back so the manifest never disagrees
// with disk.
func (p *Project) SetWafPolicy(cfg *wafpolicy.Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	before := p.WafPolicy
	p.WafPolicy = cloneWafPolicy(cfg)
	return p.writeOrRestore(func() { p.WafPolicy = before })
}

// cloneWafPolicy copies the three slices a policy carries, so a reader can
// never mutate the manifest's own arrays through the value it was handed.
func cloneWafPolicy(cfg *wafpolicy.Config) *wafpolicy.Config {
	if cfg == nil {
		return nil
	}
	out := *cfg
	out.BlockedStatuses = cloneSlice(cfg.BlockedStatuses)
	out.RateLimitedStatuses = cloneSlice(cfg.RateLimitedStatuses)
	out.ChallengeFeatures = cloneSlice(cfg.ChallengeFeatures)
	return &out
}

// cloneSlice copies a policy list and keeps its shape: an absent list stays
// nil, an empty one stays empty, so the stored policy reads back verbatim.
func cloneSlice[T any](src []T) []T {
	if src == nil {
		return nil
	}
	return append(make([]T, 0, len(src)), src...)
}
