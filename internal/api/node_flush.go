package api

// 4z product code (no upstream counterpart): before a structured declaration
// is admitted, the files it names have to be on this machine.

import "net/http"

// nodeFilesNotYetHere has a deployed node send what it wrote under the run's
// case, and reports whether that failed. On a deployed node the evidence a
// declaration names is still on that machine until the node sends it; the
// answer says so and the model can declare again. Admitting the fact without
// its evidence would look like success.
func (s *Server) nodeFilesNotYetHere(r *http.Request, nodeID, workDir string, w http.ResponseWriter) bool {
	if s.NodeSync == nil || !s.NodeSync.Deployed(nodeID) {
		return false
	}
	if err := s.NodeSync.Flush(r.Context(), nodeID, workDir); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error": "节点上的文件还没有到控制面，证据无法入库，稍后重新声明：" + err.Error(), "code": "node_sync",
		})
		return true
	}
	return false
}
