// 4z fork-owned. The settings page's OTLP export pairs for the host child.

package main

// otelEnv is the settings page's OTLP export pairs for the host child. nil
// (no settings store) adds nothing, exactly like a deployment that never
// configured them.
func (h *hub) otelEnv() []string {
	if h.settings == nil {
		return nil
	}
	return h.settings.OtelEnvList()
}
