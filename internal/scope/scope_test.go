package scope

import (
	"strconv"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// The API layer refuses the whole save when any field is bad; FieldError must
// name the offending row so the console can point at the exact input. The node
// tolerates bad rows by dropping them (row-level warnings), so a table that
// passes here never loses a row on the node: the write path is stricter than
// the judge, on purpose.
func TestValidateScopeRulesRejectsBadRows(t *testing.T) {
	cases := []struct {
		name  string
		set   scoperules.Set
		field string // the FieldError the bad row must produce
	}{
		{
			name: "invalid row action",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: "drop", Method: "*", Host: "example.com", PathPrefix: "/"},
			}},
			field: "rules[0].action",
		},
		{
			name: "empty host",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: scoperules.ActionRecord, Method: "*", Host: "  ", PathPrefix: "/"},
			}},
			field: "rules[0].host",
		},
		{
			name: "unparseable CIDR host",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: scoperules.ActionRecord, Method: "*", Host: "10.0.0.0/99", PathPrefix: ""},
			}},
			field: "rules[0].host",
		},
		{
			name: "path prefix without leading slash",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: scoperules.ActionRecord, Method: "*", Host: "example.com", PathPrefix: "admin"},
			}},
			field: "rules[0].path_prefix",
		},
		{
			name: "method is not verbs or star",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: scoperules.ActionRecord, Method: "get,post", Host: "example.com", PathPrefix: "/"},
			}},
			field: "rules[0].method",
		},
		{
			name: "duplicate id across rows",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord, Rules: []scoperules.Rule{
				{ID: "r1", Action: scoperules.ActionRecord, Method: "*", Host: "a.example.com", PathPrefix: "/"},
				{ID: "r1", Action: scoperules.ActionBlock, Method: "*", Host: "b.example.com", PathPrefix: "/"},
			}},
			field: "rules[1].id",
		},
		{
			name: "command rule with uncompilable regex",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord,
				Command: scoperules.CommandSection{Enabled: true, DefaultAction: scoperules.ActionReview, Rules: []scoperules.CommandRule{
					{ID: "c1", Action: scoperules.ActionBlock, Target: "*", Content: "nmap (["},
				}}},
			field: "command.rules[0].content",
		},
		{
			name: "command rule with unusable target",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord,
				Command: scoperules.CommandSection{Enabled: true, DefaultAction: scoperules.ActionReview, Rules: []scoperules.CommandRule{
					{ID: "c1", Action: scoperules.ActionBlock, Target: "10.0.0.0/8x", Content: "nmap"},
				}}},
			field: "command.rules[0].target",
		},
		{
			name: "duplicate command id",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord,
				Command: scoperules.CommandSection{Enabled: true, DefaultAction: scoperules.ActionReview, Rules: []scoperules.CommandRule{
					{ID: "c1", Action: scoperules.ActionBlock, Target: "*", Content: "nmap"},
					{ID: "c1", Action: scoperules.ActionRecord, Target: "*", Content: "*"},
				}}},
			field: "command.rules[1].id",
		},
		{
			name: "empty command content cell",
			set: scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord,
				Command: scoperules.CommandSection{Enabled: true, DefaultAction: scoperules.ActionReview, Rules: []scoperules.CommandRule{
					{ID: "c1", Action: scoperules.ActionBlock, Target: "*", Content: "   "},
				}}},
			field: "command.rules[0].content",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := ValidateScopeRules(tc.set)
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

func TestValidateScopeRulesRejectsBadDocument(t *testing.T) {
	// default_action is the document-level spine: the node refuses the whole
	// table when it is unusable, so the write path must refuse it first.
	errs := ValidateScopeRules(scoperules.Set{Enabled: true, DefaultAction: "deny"})
	if len(errs) == 0 || errs[0].Field != "default_action" {
		t.Fatalf("expected default_action error, got %+v", errs)
	}
	// 512 rows is the node's table cap; one more must fail here, not on the node.
	tooMany := scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionRecord}
	for i := 0; i < 513; i++ {
		tooMany.Rules = append(tooMany.Rules, scoperules.Rule{
			ID: fmtRow(i), Action: scoperules.ActionRecord, Method: "*", Host: "example.com", PathPrefix: "/",
		})
	}
	if errs := ValidateScopeRules(tooMany); len(errs) == 0 || !strings.Contains(errs[0].Field, "rules") {
		t.Fatalf("expected a rules-count error, got %+v", errs)
	}
	// A valid table passes with no errors: the happy path must stay open.
	ok := scoperules.Set{Enabled: true, DefaultAction: scoperules.ActionBlock, Shadow: true, Rules: []scoperules.Rule{
		{ID: "in-range", Action: scoperules.ActionRecord, Method: "GET|POST", Host: "10.0.0.0/8", PathPrefix: "/"},
		{ID: "wild", Action: scoperules.ActionReview, Method: "*", Host: "*.example.com", PathPrefix: "/admin"},
	}}
	if errs := ValidateScopeRules(ok); len(errs) != 0 {
		t.Fatalf("expected a valid table to pass, got %+v", errs)
	}
}

func fmtRow(i int) string { return "row-" + strconv.Itoa(i) }
