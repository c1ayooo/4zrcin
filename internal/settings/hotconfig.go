package settings

// Configuration hot update.
//
// Saving a model connection used to restart the local host unconditionally,
// which kills every session on that node. The running harness already owns a
// configuration service: ConfigService/UpdateConfig commits a shared document
// and broadcasts a reload to its scans, so a model-only save can take effect
// without a restart. The control plane falls back to the restart when the host
// is offline, refuses the update, or does not report the new provider/model
// within the bounded wait.
//
// The recon/gateway product sections ride the same document and are read when
// the node rebuilds its profile, so adding or replacing a recon source applies
// without a process restart. Clearing a credential is the exception: the Hub
// preserves an empty incoming secret, so that save still takes the restart
// path. MCP/search, traffic retention, OTel environment and optional tools are
// also still restart-only.

// ConnectConfig is the cyber.config.DistributeConfig payload for one model
// connection (shared llm section). The host normalises the single entry and
// picks it as the active profile, matching the flat llm fields the generated
// runtime yaml carries; the values are the same either way, so the hot-applied
// document and the next restart's file cannot diverge.
func (m Model) ConnectConfig() map[string]any {
	entry := map[string]any{
		"provider": m.Provider,
		"base_url": m.BaseURL,
		"api_key":  m.APIKey,
		"model":    m.Model,
	}
	if m.ContextWindow > 0 {
		entry["context_window"] = m.ContextWindow
	}
	if m.MaxTokens > 0 {
		entry["max_tokens"] = m.MaxTokens
	}
	return map[string]any{"llm": map[string]any{"providers": []any{entry}}}
}

// ReconConnectConfig is the ConfigService payload for a settings save: the
// model connection plus the recon/gateway sections that carry passive-recon
// credentials. Product sections belong under DistributeConfig.extensions; a
// top-level key would be rejected by the proto decoder. The Hub rebuilds the
// node profile from this document, so a non-clearing recon save applies
// without a process restart. A section the operator never configured is
// absent, which tells the Hub to keep its stored value.
func (s *Store) ReconConnectConfig(m Model) (map[string]any, error) {
	config := m.ConnectConfig()
	sections, err := s.SharedProductSections()
	if err != nil {
		return nil, err
	}
	extensions := map[string]any{}
	for _, key := range []string{"recon", "gateway"} {
		if fields, ok := sections[key]; ok {
			extensions[key] = fields
		}
	}
	if len(extensions) > 0 {
		config["extensions"] = extensions
	}
	return config, nil
}
