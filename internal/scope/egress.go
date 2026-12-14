package scope

// EgressConfig is the per-project egress binding as saved: whether it is on
// and the proxy URL (credentials included). Disabled is a stored state, not a
// deletion.
type EgressConfig struct {
	Enabled bool
	URL     string
}
