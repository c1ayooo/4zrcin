package main

import (
	"path/filepath"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// runtimeHarnessArgs is shared by boot and settings-driven restarts. Passing an
// explicit, filtered document prevents the harness from discovering and parsing
// the operator's file, where 4zrcin keeps metadata such as profile pause state.
//
// There are three documents (4z: cyber-audit is the third one) because the
// three harness processes read different sections. The scan declares the
// product sections (mcp/search/guardrail/jev) and reads the full file; the
// Hub's strict validator rejects sections it does not declare, so it reads the
// shared-only projection; cyber-audit declares no product section at all and
// reads the model connection alone. All three are generated from the same
// operator file, so a save reaches each without a second source.
func runtimeHarnessArgs(st *settings.Store, dataDir string, m settings.Model) (hubArgs, scanArgs, auditArgs []string, err error) {
	dir := filepath.Join(dataDir, "host", "config")
	scanPath, err := st.RuntimeConfig(dir)
	if err != nil {
		return nil, nil, nil, err // 4z
	}
	hubPath, err := st.SharedRuntimeConfig(dir)
	if err != nil {
		return nil, nil, nil, err // 4z
	}
	auditPath, err := st.AuditRuntimeConfig(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	modelArgs := m.Args()
	// 4z: audit takes no model flags; the window and the cap travel in its document (auditArgsFor).
	return append([]string{"--config", hubPath}, modelArgs...), append([]string{"--config", scanPath}, modelArgs...),
		auditArgsFor(auditPath, dataDir), nil
}

// auditArgsFor is the flag tail of a local audit run: its own document (when
// the instance has a settings document to project) and the instance's harness
// data directory. Unpinned, cyber-audit resolves its data directory
// "workdir/.cyber first": a case that happens to carry a .cyber directory gets
// the bundled tools extracted into it, where neither the scan nor the tools
// page looks. The scan's directory is the shared arsenal.
//
// Nothing that can change after launch is in it (4z): the window and the output
// cap travel inside the document, so arguments frozen at host launch — the
// GitHub tool's ZRCIN_AUDIT_ARGS — keep reading the current model.
func auditArgsFor(configPath, dataDir string) []string {
	args := []string{}
	if configPath != "" {
		args = append(args, "--config", configPath)
	}
	return append(args, "--data-dir", filepath.Join(dataDir, ".cyber")) // 4z: nothing that can change after launch
}
