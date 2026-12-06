package scope

import (
	"time"

	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// The project ledger's fence rows. Each is control state with the documents'
// editing contract: the row carries its own revision, and a save compares the
// revision the caller read before overwriting. The wire schema inside Set /
// Config is the harness fork's own types, so a saved row round-trips into the
// turn extension byte-for-byte.

// ScopeRulesRow is the project's machine-matchable rule table plus its
// revision metadata. One row per project (row id "project").
type ScopeRulesRow struct {
	Revision  uint64         `json:"revision"`
	UpdatedAt time.Time      `json:"updated_at,omitempty"`
	UpdatedBy string         `json:"updated_by,omitempty"`
	Set       scoperules.Set `json:"set"`
}

// EgressRow is the project's egress binding plus its revision metadata. One
// row per project (row id "project").
type EgressRow struct {
	Revision  uint64       `json:"revision"`
	UpdatedAt time.Time    `json:"updated_at,omitempty"`
	UpdatedBy string       `json:"updated_by,omitempty"`
	Config    EgressConfig `json:"config"`
}
