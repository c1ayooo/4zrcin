package api

// Directory-level file operations over the node channel (4zrcin ticket 35-07):
// list, mkdir, rename, delete. The executor validates paths with the protocol
// library's one implementation; this layer forwards them unchanged. Large
// reads and writes belong to the interactive bridge, not this channel.

import (
	"fmt"
	"net/http"
	"time"

	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/store"
)

type opsFileInput struct {
	NodeID string `json:"node_id"`
	Path   string `json:"path"`
	Target string `json:"target"`
}

func (s *Server) listOpsFiles(w http.ResponseWriter, r *http.Request) {
	s.handleOpsFile(w, r, probe.OpListDir)
}

func (s *Server) mkdirOpsFiles(w http.ResponseWriter, r *http.Request) {
	s.handleOpsFile(w, r, probe.OpMkdir)
}

func (s *Server) renameOpsFiles(w http.ResponseWriter, r *http.Request) {
	s.handleOpsFile(w, r, probe.OpRename)
}

func (s *Server) deleteOpsFiles(w http.ResponseWriter, r *http.Request) {
	s.handleOpsFile(w, r, probe.OpDelete)
}

func (s *Server) handleOpsFile(w http.ResponseWriter, r *http.Request, op probe.Op) {
	var in opsFileInput
	if !s.decodeOpsDatabase(w, r, &in) {
		return
	}
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	task := probe.Task{
		RequestID:  store.NewID("opreq"),
		Op:         op,
		NotAfter:   time.Now().Add(opsWait),
		Connection: entry.Connection.Spec(),
		Credential: probe.Credential{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		},
		Path:   in.Path,
		Target: in.Target,
	}
	receipt, ok := s.runOpsTask(w, r, entry, in.NodeID, task)
	s.recordAction("ops_file_"+string(op), entry.ID, opsFileSummary(entry, in, receipt))
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"receipt": receipt})
}

func opsFileSummary(entry opsledger.Entry, in opsFileInput, receipt probe.Receipt) string {
	target := in.Path
	if in.Target != "" {
		target += " -> " + in.Target
	}
	status := "ok"
	if receipt.Error != nil {
		status = "failed:" + receipt.Error.Code
	}
	return fmt.Sprintf("%s @%s %s %s -> file %s %s",
		collab.OperatorID, time.Now().Format(time.RFC3339), entry.Connection.Kind(), entry.Connection.Address(), target, status)
}
