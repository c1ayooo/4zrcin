package scope

import (
	"strings"
	"testing"
)

// The instance red lines ride every turn of every project, so a bad pattern
// must be refused at save time: the node's Parse refuses the whole set on an
// uncompilable regex, and a set the node refuses would leave the instance
// unfenced while the console reports it configured.
func TestValidateFenceRejectsBadRows(t *testing.T) {
	cases := []struct {
		name  string
		cfg   FenceConfig
		field string
	}{
		{
			name: "uncompilable command pattern",
			cfg: FenceConfig{EnabledCommands: true, Commands: []FenceCommand{
				{ID: "g1", Pattern: "rm -rf (", Action: "deny"},
			}},
			field: "commands[0].pattern",
		},
		{
			name: "command action is not deny/review",
			cfg: FenceConfig{EnabledCommands: true, Commands: []FenceCommand{
				{ID: "g1", Pattern: "shutdown", Action: "block"},
			}},
			field: "commands[0].action",
		},
		{
			name: "empty command pattern",
			cfg: FenceConfig{EnabledCommands: true, Commands: []FenceCommand{
				{ID: "g1", Pattern: "  ", Action: "deny"},
			}},
			field: "commands[0].pattern",
		},
		{
			name: "domain row with unparseable CIDR",
			cfg: FenceConfig{EnabledDomains: true, Domains: []FenceDomain{
				{ID: "d1", Host: "10.0.0.0/x"},
			}},
			field: "domains[0].host",
		},
		{
			name: "domain row that is neither domain nor CIDR",
			cfg: FenceConfig{EnabledDomains: true, Domains: []FenceDomain{
				{ID: "d1", Host: "not a host"},
			}},
			field: "domains[0].host",
		},
		{
			name: "duplicate command id",
			cfg: FenceConfig{EnabledCommands: true, Commands: []FenceCommand{
				{ID: "g1", Pattern: "a", Action: "deny"},
				{ID: "g1", Pattern: "b", Action: "review"},
			}},
			field: "commands[1].id",
		},
		{
			name: "duplicate domain id across lists",
			cfg: FenceConfig{EnabledDomains: true, EnabledAllowDomains: true,
				Domains:      []FenceDomain{{ID: "d1", Host: "evil.example.com"}},
				AllowDomains: []FenceDomain{{ID: "d1", Host: "dns.example.com"}},
			},
			field: "allow_domains[0].id",
		},
		{
			// An allow row naming every host unfences the whole instance; the
			// node drops it with a warning, the write path refuses it outright.
			name: "allow row naming every host",
			cfg: FenceConfig{EnabledAllowDomains: true, AllowDomains: []FenceDomain{
				{ID: "a1", Host: "*"},
			}},
			field: "allow_domains[0].host",
		},
		{
			name: "allow row with zero-length CIDR",
			cfg: FenceConfig{EnabledAllowDomains: true, AllowDomains: []FenceDomain{
				{ID: "a1", Host: "0.0.0.0/0"},
			}},
			field: "allow_domains[0].host",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := ValidateFence(tc.cfg)
			if len(errs) == 0 {
				t.Fatalf("expected a field error naming %s, got none", tc.field)
			}
			found := false
			for _, e := range errs {
				if e.Field == tc.field {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected an error on %s, got %+v", tc.field, errs)
			}
		})
	}
}

// A deny row MAY name "*": blocking every host is the instance's own red line,
// the operator's to draw. Only the allow list forbids it.
func TestValidateFenceAllowsWildcardDeny(t *testing.T) {
	cfg := FenceConfig{
		EnabledCommands: true,
		Commands: []FenceCommand{
			{ID: "g1", Pattern: `rm\s+-rf\s+/`, Action: "deny"},
			{ID: "g2", Pattern: `sudo`, Action: "review"},
		},
		EnabledDomains:      true,
		Domains:             []FenceDomain{{ID: "d1", Host: "*.gov.cn"}},
		EnabledAllowDomains: true,
		AllowDomains:        []FenceDomain{{ID: "a1", Host: "dns.alidns.com"}},
	}
	if errs := ValidateFence(cfg); len(errs) != 0 {
		t.Fatalf("expected a valid fence to pass, got %+v", errs)
	}
	wild := FenceConfig{EnabledDomains: true, Domains: []FenceDomain{{ID: "d1", Host: "*"}}}
	if errs := ValidateFence(wild); len(errs) != 0 {
		t.Fatalf("expected a wildcard deny row to pass, got %+v", errs)
	}
}

func TestValidateEgressURL(t *testing.T) {
	for _, ok := range []string{
		"http://127.0.0.1:8080",
		"socks5://user:pass@proxy.example.com:1080",
		"https://gate.corp.internal",
	} {
		if err := ValidateEgressURL(ok); err != nil {
			t.Fatalf("ValidateEgressURL(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{
		"",
		"not a url",
		"ftp://x.example.com",
		"http://",
		"/relative/only",
	} {
		if err := ValidateEgressURL(bad); err == nil {
			t.Fatalf("ValidateEgressURL(%q) = nil, want an error", bad)
		}
	}
	// The mask the read API returns must never round-trip as a real endpoint:
	// saving "***" verbatim would bind sessions to a host that cannot dial.
	if err := ValidateEgressURL("http://***@proxy.example.com:8080"); err == nil || !strings.Contains(err.Error(), "***") {
		t.Fatalf("ValidateEgressURL(mask) = %v, want an error naming the mask", err)
	}
}
