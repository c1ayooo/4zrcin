package scope

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/chainreactors/cyber/aop/payloads"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
	"google.golang.org/protobuf/types/known/anypb"
)

// EgressConfig is the per-project egress binding as saved: whether it is on
// and the proxy URL (credentials included). Disabled is a stored state, not a
// deletion — the disabled draft rides the turn so a live session learns the
// endpoint was switched off and drops its binding.
type EgressConfig struct {
	Enabled bool
	URL     string
}

// TurnInput gathers the three fence configurations as the control plane
// stores them. A nil member means "not configured": that extension is not
// sent at all, and the node judges nothing for it.
type TurnInput struct {
	ScopeRules *scoperules.Set // the project rule table (enabled or disabled draft)
	Fence      *FenceConfig    // the instance red lines
	Egress     *EgressConfig   // the project egress binding
}

// TurnExtensions builds the fence extensions one dispatch carries. It
// re-validates the input instead of trusting the caller: a table that would
// fail the write path fails here too, with every field error attached, so a
// hand-edited ledger cannot turn into a silently narrowed fence on the node.
// Nothing configured yields an empty slice.
func TurnExtensions(in TurnInput) ([]*anypb.Any, error) {
	var errs []FieldError
	var scopeJSON []byte
	if in.ScopeRules != nil {
		if rowErrs := ValidateScopeRules(*in.ScopeRules); len(rowErrs) > 0 {
			errs = append(errs, rowErrs...)
		} else {
			raw, err := json.Marshal(*in.ScopeRules)
			if err != nil {
				errs = append(errs, FieldError{Field: "set", Message: fmt.Sprintf("无法编码为节点载荷: %v", err)})
			}
			scopeJSON = raw
		}
	}
	var fenceJSON []byte
	if in.Fence != nil {
		if fenceErrs := ValidateFence(*in.Fence); len(fenceErrs) > 0 {
			errs = append(errs, fenceErrs...)
		} else {
			raw, err := json.Marshal(in.Fence.WireSet())
			if err != nil {
				errs = append(errs, FieldError{Field: "fence", Message: fmt.Sprintf("无法编码为节点载荷: %v", err)})
			}
			fenceJSON = raw
		}
	}
	var egressJSON []byte
	if in.Egress != nil {
		if err := ValidateEgressURL(in.Egress.URL); err != nil {
			errs = append(errs, FieldError{Field: "egress.url", Message: err.Error()})
		} else {
			raw, err := json.Marshal(payloads.EgressProxyPayload{Enabled: in.Egress.Enabled, URL: in.Egress.URL})
			if err != nil {
				errs = append(errs, FieldError{Field: "egress", Message: fmt.Sprintf("无法编码为节点载荷: %v", err)})
			}
			egressJSON = raw
		}
	}
	if len(errs) > 0 {
		return nil, errors.New(fieldErrorsMessage(errs))
	}
	// Marshaling a present member never yields an empty payload, so the
	// upstream wrappers attach exactly the extensions this input names.
	var exts []*anypb.Any
	if ext := payloads.ScopeRulesExtension(scopeJSON); ext != nil {
		exts = append(exts, ext)
	}
	if ext := payloads.GlobalFenceExtension(fenceJSON); ext != nil {
		exts = append(exts, ext)
	}
	if ext := payloads.EgressProxyExtension(egressJSON); ext != nil {
		exts = append(exts, ext)
	}
	return exts, nil
}

// fieldErrorsMessage flattens the field errors into one dispatch-log line.
// The API layer reports them structured; this text form is for the caller
// that only logs (the dispatch loop of the remote-node line).
func fieldErrorsMessage(errs []FieldError) string {
	out := ""
	for i, e := range errs {
		if i > 0 {
			out += "；"
		}
		out += e.Error()
	}
	return out
}
