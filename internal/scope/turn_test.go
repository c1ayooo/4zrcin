package scope

import (
	"testing"

	"github.com/chainreactors/cyber/aop/payloads"
	"github.com/chainreactors/cyber/exts/4zfence/globalfence"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
	"google.golang.org/protobuf/types/known/anypb"
)

func sampleScopeRules() scoperules.Set {
	return scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionBlock, Shadow: true,
		Rules: []scoperules.Rule{
			{ID: "in-range", Action: scoperules.ActionRecord, Method: "GET|POST", Host: "10.0.0.0/8", PathPrefix: "/"},
		},
		Command: scoperules.CommandSection{
			Enabled: true, DefaultAction: scoperules.ActionReview,
			Rules: []scoperules.CommandRule{
				{ID: "no-tunnel", Action: scoperules.ActionBlock, Target: "*", Content: `/dev/tcp/`, Desc: "反弹 shell"},
			},
		},
	}
}

// The dispatch contract with the "not configured" state: nothing saved, no
// extension — the node then judges nothing instead of inventing a fence.
func TestTurnExtensionsEmptyWhenUnconfigured(t *testing.T) {
	exts, err := TurnExtensions(TurnInput{})
	if err != nil {
		t.Fatalf("TurnExtensions(empty) = %v, want nil error", err)
	}
	if len(exts) != 0 {
		t.Fatalf("TurnExtensions(empty) = %d extensions, want none", len(exts))
	}
}

// The saved table must reach the node exactly as stored: parse it back with
// the node's own parser and require identical rows and no row-level warnings.
// A round trip that dropped or rewrote a row would silently narrow the fence
// the operator believes is running.
func TestTurnExtensionsScopeRulesRoundTrip(t *testing.T) {
	set := sampleScopeRules()
	exts, err := TurnExtensions(TurnInput{ScopeRules: &set})
	if err != nil {
		t.Fatalf("TurnExtensions = %v, want nil", err)
	}
	if len(exts) != 1 {
		t.Fatalf("want exactly the scope-rules extension, got %d", len(exts))
	}
	if exts[0].GetTypeUrl() != payloads.ScopeRulesExtensionURL {
		t.Fatalf("type url = %q, want %q", exts[0].GetTypeUrl(), payloads.ScopeRulesExtensionURL)
	}
	back, err := scoperules.Parse(exts[0].GetValue())
	if err != nil {
		t.Fatalf("node parser refused the payload: %v", err)
	}
	if len(back.Warnings) != 0 {
		t.Fatalf("node dropped rows the console accepted: %v", back.Warnings)
	}
	if back.Enabled != set.Enabled || back.DefaultAction != set.DefaultAction || back.Shadow != set.Shadow {
		t.Fatalf("document fields drifted: %+v vs %+v", back, set)
	}
	if len(back.Rules) != 1 || back.Rules[0].ID != "in-range" || back.Rules[0].Host != "10.0.0.0/8" {
		t.Fatalf("traffic rows drifted: %+v", back.Rules)
	}
	if len(back.Command.Rules) != 1 || back.Command.Rules[0].ID != "no-tunnel" || back.Command.DefaultAction != scoperules.ActionReview {
		t.Fatalf("command rows drifted: %+v", back.Command)
	}
}

// A disabled table rides the turn as well: the node keeps a session's last
// set until a new payload arrives, so "off" must be delivered, not withheld.
func TestTurnExtensionsSendsDisabledDraft(t *testing.T) {
	set := sampleScopeRules()
	set.Enabled = false
	exts, err := TurnExtensions(TurnInput{ScopeRules: &set})
	if err != nil {
		t.Fatalf("TurnExtensions = %v", err)
	}
	back, err := scoperules.Parse(exts[0].GetValue())
	if err != nil {
		t.Fatalf("node parser refused the payload: %v", err)
	}
	if back.Enabled {
		t.Fatal("disabled draft arrived enabled")
	}
}

func TestTurnExtensionsGlobalFenceRoundTrip(t *testing.T) {
	cfg := FenceConfig{
		EnabledCommands:     true,
		Commands:            []FenceCommand{{ID: "g1", Pattern: `rm\s+-rf\s+/`, Action: "deny", Desc: "删根"}},
		EnabledDomains:      true,
		Domains:             []FenceDomain{{ID: "d1", Host: "10.9.0.0/16"}},
		EnabledAllowDomains: true,
		AllowDomains:        []FenceDomain{{ID: "a1", Host: "dns.alidns.com"}},
	}
	exts, err := TurnExtensions(TurnInput{Fence: &cfg})
	if err != nil {
		t.Fatalf("TurnExtensions = %v", err)
	}
	if len(exts) != 1 || exts[0].GetTypeUrl() != payloads.GlobalFenceExtensionURL {
		t.Fatalf("want exactly the global-fence extension, got %+v", exts)
	}
	back, err := globalfence.Parse(exts[0].GetValue())
	if err != nil {
		t.Fatalf("node parser refused the payload: %v", err)
	}
	if len(back.Warnings) != 0 {
		t.Fatalf("node dropped rows the console accepted: %v", back.Warnings)
	}
	if !back.BuiltinEnabled {
		// 4zrcin does not manage the engine's built-in list; the payload must
		// carry the factory state, not accidentally switch it off.
		t.Fatal("payload switched off the engine's built-in list")
	}
	if !back.EnabledCommands || len(back.Commands) != 1 || back.Commands[0].Pattern != `rm\s+-rf\s+/` || back.Commands[0].Action != "deny" {
		t.Fatalf("command red lines drifted: %+v", back.Commands)
	}
	if !back.EnabledDomains || len(back.Domains) != 1 || back.Domains[0].Host != "10.9.0.0/16" {
		t.Fatalf("domain red lines drifted: %+v", back.Domains)
	}
	if !back.EnabledAllowDomains || len(back.AllowDomains) != 1 || back.AllowDomains[0].Host != "dns.alidns.com" {
		t.Fatalf("allow domains drifted: %+v", back.AllowDomains)
	}
}

func TestTurnExtensionsEgressRoundTrip(t *testing.T) {
	egress := &EgressConfig{Enabled: true, URL: "socks5://user:secret@proxy.example.com:1080"}
	exts, err := TurnExtensions(TurnInput{Egress: egress})
	if err != nil {
		t.Fatalf("TurnExtensions = %v", err)
	}
	if len(exts) != 1 || exts[0].GetTypeUrl() != payloads.EgressProxyExtensionURL {
		t.Fatalf("want exactly the egress extension, got %+v", exts)
	}
	payload, ok := payloads.ParseEgressProxy(exts[0])
	if !ok {
		t.Fatal("node parser refused the egress payload")
	}
	if !payload.Enabled || payload.URL != egress.URL {
		t.Fatalf("egress drifted: %+v", payload)
	}
	// The disabled draft clears a live session's binding; it must ride too.
	off := &EgressConfig{Enabled: false, URL: egress.URL}
	exts, err = TurnExtensions(TurnInput{Egress: off})
	if err != nil {
		t.Fatalf("TurnExtensions(disabled) = %v", err)
	}
	payload, ok = payloads.ParseEgressProxy(exts[0])
	if !ok || payload.Enabled {
		t.Fatalf("disabled draft drifted: %+v ok=%v", payload, ok)
	}
}

func TestTurnExtensionsAllThree(t *testing.T) {
	set := sampleScopeRules()
	fence := FenceConfig{EnabledDomains: true, Domains: []FenceDomain{{ID: "d1", Host: "evil.example.com"}}}
	egress := &EgressConfig{Enabled: true, URL: "http://127.0.0.1:8080"}
	exts, err := TurnExtensions(TurnInput{ScopeRules: &set, Fence: &fence, Egress: egress})
	if err != nil {
		t.Fatalf("TurnExtensions = %v", err)
	}
	urls := map[string]bool{}
	for _, ext := range exts {
		urls[ext.GetTypeUrl()] = true
	}
	for _, want := range []string{payloads.ScopeRulesExtensionURL, payloads.GlobalFenceExtensionURL, payloads.EgressProxyExtensionURL} {
		if !urls[want] {
			t.Fatalf("missing extension %s, got %v", want, urls)
		}
	}
}

// A table that fails validation must fail the turn's construction, not ride
// out half-formed: the caller reports the error instead of dispatching an
// unfenced or unparsable turn.
func TestTurnExtensionsRejectsInvalidInput(t *testing.T) {
	bad := scoperules.Set{Enabled: true, DefaultAction: "deny"}
	if _, err := TurnExtensions(TurnInput{ScopeRules: &bad}); err == nil {
		t.Fatal("expected an error for an invalid scope-rule table")
	}
	badFence := FenceConfig{EnabledCommands: true, Commands: []FenceCommand{{ID: "g1", Pattern: "(", Action: "deny"}}}
	if _, err := TurnExtensions(TurnInput{Fence: &badFence}); err == nil {
		t.Fatal("expected an error for an invalid fence config")
	}
	badEgress := &EgressConfig{Enabled: true, URL: "not a url"}
	if _, err := TurnExtensions(TurnInput{Egress: badEgress}); err == nil {
		t.Fatal("expected an error for an invalid egress URL")
	}
	if exts := []*anypb.Any(nil); len(exts) != 0 {
		t.Fatal("sanity")
	}
}
