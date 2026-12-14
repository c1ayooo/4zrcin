package api

// The first real remote operation (4zrcin ticket 35-05): probe one ledger
// connection. The handler only loads the row, checks the project range and the
// instance fence, builds the module's task and hands it to the node channel;
// the executor lives in the 4zops extension on the node. Credentials travel in
// the task ticket/body only and the receipt never carries them.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// OpsProbeRunner runs one task on a node. The runner in internal/opsprobe is
// the production implementation; tests supply a fake.
type OpsProbeRunner interface {
	Run(ctx context.Context, nodeID string, task probe.Task) (probe.Receipt, error)
}

// opsWait bounds one remote operation (the shelltask.Wait value: one lifetime,
// no retry, an operation nobody answered may still have run).
const opsWait = 75 * time.Second

func (s *Server) probeOpsConnection(w http.ResponseWriter, r *http.Request) {
	if !s.requireOpsSealer(w, "探测") {
		return
	}
	entry, err := opsledger.Get(s.CaseRoot, r.PathValue("id"))
	switch {
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return
	}
	credential, err := s.ProductState().OpsSealer.Open(entry.ID, entry.Sealed)
	if err != nil {
		writeErr(w, http.StatusConflict, "解封连接凭据失败：实例密钥可能已轮换，请重新登记")
		return
	}

	var in struct {
		NodeID string `json:"node_id"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "探测请求 JSON 无效或过大")
			return
		}
	}

	nodeID := strings.TrimSpace(in.NodeID)
	if nodeID == "" {
		nodeID = s.LocalNode
	}
	if nodeID == "" {
		s.recordAction("ops_probe", entry.ID, opsProbeFailureSummary(entry, "failed:no_node"))
		writeErr(w, http.StatusBadRequest, "没有可用的执行节点：请在请求里指定 node_id")
		return
	}
	if s.ProductState().OpsProbe == nil {
		s.recordAction("ops_probe", entry.ID, opsProbeFailureSummary(entry, "failed:node_unsupported"))
		writeErr(w, http.StatusServiceUnavailable, "本实例没有远程操作执行通道")
		return
	}
	task := probe.Task{
		RequestID:  store.NewID("opreq"),
		Op:         probe.OpProbe,
		NotAfter:   time.Now().Add(opsWait),
		Connection: entry.Connection.Spec(),
		Credential: probe.Credential{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		},
	}
	if err := task.Validate(); err != nil {
		s.recordAction("ops_probe", entry.ID, opsProbeFailureSummary(entry, "failed:invalid"))
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), opsWait)
	defer cancel()
	receipt, err := s.ProductState().OpsProbe.Run(ctx, nodeID, task)
	if err != nil {
		s.recordAction("ops_probe", entry.ID, opsProbeFailureSummary(entry, "failed:channel"))
		writeErr(w, http.StatusBadGateway, "远程操作通道失败："+err.Error())
		return
	}
	if receipt.Error != nil && receipt.Error.Code == probe.CodeNodeUnsupported {
		s.recordAction("ops_probe", entry.ID, opsProbeFailureSummary(entry, "failed:node_unsupported"))
		writeErr(w, http.StatusServiceUnavailable, receipt.Error.Message)
		return
	}
	record := opsledger.ProbeRecord{OK: receipt.OK, Fingerprint: receipt.Fingerprint, Version: receipt.Version}
	if receipt.Error != nil {
		record.ErrorCode, record.ErrorMessage = receipt.Error.Code, receipt.Error.Message
	}
	if _, err := opsledger.RecordProbe(s.CaseRoot, entry.ID, record); err != nil {
		s.recordAction("ops_probe_history", entry.ID, "failed:"+err.Error())
	}
	s.recordAction("ops_probe", entry.ID, opsProbeSummary(entry, receipt))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"receipt": receipt})
}

// opsProbeSummary is the project action log line: who, when, which
// connection, the operation and its result. It never carries a credential.
func opsProbeSummary(entry opsledger.Entry, receipt probe.Receipt) string {
	if !receipt.OK {
		if receipt.Error != nil {
			return opsProbeFailureSummary(entry, "failed:"+receipt.Error.Code)
		}
		return opsProbeFailureSummary(entry, "failed")
	}
	if receipt.Fingerprint != "" {
		return opsProbeFailureSummary(entry, "ok fingerprint="+receipt.Fingerprint)
	}
	return opsProbeFailureSummary(entry, "ok version="+receipt.Version)
}

func opsProbeFailureSummary(entry opsledger.Entry, status string) string {
	connection := entry.Connection
	return fmt.Sprintf("%s @%s %s %s -> %s", collab.OperatorID, time.Now().Format(time.RFC3339), connection.Kind(), connection.Address(), status)
}
