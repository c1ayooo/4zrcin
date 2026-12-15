package nodesync

// JoinFile is what a deployed node is given when it joins: the console and
// Hub as this node reaches them, its node credential, and where the case
// workspace and rule library copy live. The control plane writes it
// (internal/pierdeploy); the node agent reads it and nothing else.

// JoinFile is the join document on disk (0600).
type JoinFile struct {
	// ServerURL is the Hub as this node reaches it, its access token in the
	// userinfo.
	ServerURL string `json:"server_url"`
	// APIURL is the console as this node reaches it.
	APIURL string `json:"api_url"`
	// NodeToken is the node's credential for the node face. It exists here
	// and in the control plane's hash; the file is 0600.
	NodeToken string `json:"node_token"`
	NodeID    string `json:"node_id"`
	NodeName  string `json:"node_name"`
	// Workspace is the control plane's cases root, at the same absolute path
	// here: the brief names case paths, so they have to resolve. It is also
	// the scan process's working directory.
	Workspace string `json:"workspace"`
	// RulesDir is this node's copy of the rule library, handed to the scan as
	// CYBER_RULES_DIR. Empty places it under the agent's state directory.
	RulesDir string `json:"rules_dir,omitempty"`
}
