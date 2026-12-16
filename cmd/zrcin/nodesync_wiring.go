package main

// 4z product code (no upstream counterpart): the deployed nodes' registry
// and their face (internal/nodesync), wired to the hub's project list.

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/nodesync"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// nodesFile is the deployed nodes' record, under the data directory.
const nodesFile = "pier-nodes.json"

// newNodesync opens the deployed nodes' registry and builds their face. A
// record that cannot be read is why this start has no node face: every
// deployed node then answers "not a case of this instance" rather than
// being handed an empty registry that would re-issue it.
func newNodesync(dataDir, rulesDir string, mgr *project.Manager, logf func(string, ...any)) (*nodesync.Registry, *nodesync.Face, *nodesync.Coordinator, error) {
	reg, err := nodesync.OpenRegistry(filepath.Join(dataDir, nodesFile))
	if err != nil {
		return nil, nil, nil, err
	}
	face := &nodesync.Face{
		Registry: reg,
		Queue:    nodesync.NewQueue(),
		Locate:   caseOwner(mgr),
		Sync:     &nodesync.CaseSync{RulesDir: rulesDir},
		Logf:     logf,
	}
	coord := nodesync.NewCoordinator(reg, face.Queue)
	coord.Logf = logf
	return reg, face, coord, nil
}

// caseOwner maps an absolute case directory to the project that owns it: a
// case is a direct child of a loaded project's cases directory. Anything
// else — the cases root itself, a nested path, another project's tree — is
// not a case of this instance.
func caseOwner(mgr *project.Manager) func(caseDir string) (string, bool) {
	return func(caseDir string) (string, bool) {
		clean := filepath.Clean(caseDir)
		if mgr == nil {
			return "", false
		}
		for _, p := range mgr.All() {
			if filepath.Dir(clean) == filepath.Clean(p.CaseDir) {
				return p.ID, true
			}
		}
		return "", false
	}
}

// serveNode is the node face (/node/api/...). The auth gate passes the
// prefix through; the face authenticates each node by its token.
func (h *hub) serveNode(w http.ResponseWriter, r *http.Request) {
	if h.nodeFace == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "节点面不可用：" + strings.TrimSpace(h.nodesErr),
		})
		return
	}
	h.nodeFace.ServeHTTP(w, r)
}
