package api

// Database operations over the node directive channel (4zrcin ticket 35-06):
// catalog, browse, query, and a per-connection query history with rerun. The
// handler loads the ledger row, checks the one scope function, builds the
// module's task and hands it to the node. The write switch is enforced in the
// node executor (ops.ExecuteQuery); the interface cannot bypass it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/store"
)

type opsCatalogInput struct {
	NodeID   string `json:"node_id"`
	Level    string `json:"level"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
}

type opsBrowseInput struct {
	NodeID   string `json:"node_id"`
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
	Limit    int    `json:"limit"`
	Offset   int    `json:"offset"`
}

type opsQueryInput struct {
	NodeID    string `json:"node_id"`
	Statement string `json:"statement"`
}

type opsRerunInput struct {
	NodeID string `json:"node_id"`
}

func (s *Server) catalogOpsConnection(w http.ResponseWriter, r *http.Request) {
	var in opsCatalogInput
	if !s.decodeOpsDatabase(w, r, &in) {
		return
	}
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	task := newOpsTask(entry, credential, probe.OpCatalog)
	task.Catalog = &probe.CatalogRequest{
		Level: ops.CatalogLevel(in.Level), Database: in.Database, Schema: in.Schema, Table: in.Table,
	}
	receipt, ok := s.runOpsTask(w, r, entry, in.NodeID, task)
	s.recordAction("ops_catalog", entry.ID, opsDatabaseSummary(entry, "catalog "+catalogTarget(in), receipt))
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"receipt": receipt})
}

func (s *Server) browseOpsConnection(w http.ResponseWriter, r *http.Request) {
	var in opsBrowseInput
	if !s.decodeOpsDatabase(w, r, &in) {
		return
	}
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	task := newOpsTask(entry, credential, probe.OpBrowse)
	task.Browse = &ops.BrowseTarget{Database: in.Database, Schema: in.Schema, Name: in.Table}
	task.Limit, task.Offset = in.Limit, in.Offset
	receipt, ok := s.runOpsTask(w, r, entry, in.NodeID, task)
	s.recordAction("ops_browse", entry.ID, opsDatabaseSummary(entry, "browse "+browseTarget(in), receipt))
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"receipt": receipt})
}

func (s *Server) queryOpsConnection(w http.ResponseWriter, r *http.Request) {
	var in opsQueryInput
	if !s.decodeOpsDatabase(w, r, &in) {
		return
	}
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	task := newOpsTask(entry, credential, probe.OpQuery)
	task.Statement = in.Statement
	s.runAndRecordQuery(w, r, entry, in.NodeID, task, "")
}

func (s *Server) rerunOpsQuery(w http.ResponseWriter, r *http.Request) {
	var in opsRerunInput
	if r.ContentLength != 0 {
		if !s.decodeOpsDatabase(w, r, &in) {
			return
		}
	}
	entry, credential, ok := s.opsConnectionRow(w, r)
	if !ok {
		return
	}
	old, err := opsledger.FindQuery(s.CaseRoot, entry.ID, r.PathValue("query"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "查询历史里没有这条记录")
		return
	}
	nodeID := strings.TrimSpace(in.NodeID)
	if nodeID == "" {
		nodeID = old.NodeID
	}
	task := newOpsTask(entry, credential, probe.OpQuery)
	task.Statement = old.Statement
	s.runAndRecordQuery(w, r, entry, nodeID, task, old.ID)
}

// runAndRecordQuery executes one query task and appends its structured history
// record before answering. A history write failure is reported: the query may
// have run, and choosing silence would hide that.
func (s *Server) runAndRecordQuery(w http.ResponseWriter, r *http.Request, entry opsledger.Entry, nodeID string, task probe.Task, rerunOf string) {
	nodeID = s.opsNodeID(nodeID)
	receipt, ok := s.runOpsTask(w, r, entry, nodeID, task)
	if !ok {
		// The receipt carries the scope/node/channel failure; history records
		// the attempt so a refused write still leaves its statement and reason.
		if _, err := s.recordQueryHistory(entry, nodeID, task.Statement, receipt, rerunOf); err != nil {
			s.recordAction("ops_query_history", entry.ID, "failed:"+err.Error())
		}
		s.recordAction("ops_query", entry.ID, opsDatabaseSummary(entry, "query", receipt))
		return
	}
	record, err := s.recordQueryHistory(entry, nodeID, task.Statement, receipt, rerunOf)
	if err != nil {
		s.recordAction("ops_query", entry.ID, opsDatabaseSummary(entry, "query", receipt))
		writeErr(w, http.StatusInternalServerError, "查询已执行，但查询历史写入失败："+err.Error())
		return
	}
	s.recordAction("ops_query", entry.ID, opsDatabaseSummary(entry, "query", receipt))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"receipt": receipt, "history_id": record.ID})
}

func (s *Server) recordQueryHistory(entry opsledger.Entry, nodeID, statement string, receipt probe.Receipt, rerunOf string) (opsledger.QueryRecord, error) {
	record := opsledger.QueryRecord{
		ID: opsledger.NewQueryID(), ConnectionID: entry.ID, At: time.Now(),
		By: collab.OperatorID, NodeID: nodeID, Statement: statement, RerunOf: rerunOf,
	}
	if receipt.Error == nil {
		record.ErrorCode = ""
	} else {
		record.ErrorCode = receipt.Error.Code
		record.ErrorMessage = receipt.Error.Message
	}
	if receipt.Query != nil {
		record.ReadOnly = receipt.Query.ReadOnly
		record.Affected = receipt.Query.Affected
	}
	if err := opsledger.AppendQuery(s.CaseRoot, record); err != nil {
		return opsledger.QueryRecord{}, err
	}
	return record, nil
}

// runOpsTask performs the scope check, node selection and one channel
// call. A false result means the HTTP error has been written; the returned
// receipt still names the reason for the audit record.
func (s *Server) runOpsTask(w http.ResponseWriter, r *http.Request, entry opsledger.Entry, nodeID string, task probe.Task) (probe.Receipt, bool) {
	if task.Op.File() {
		if entry.Connection.Kind() != ops.KindSSH {
			receipt := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
				Code: probe.CodeUnsupportedKind, Message: "这条连接不是 SSH 连接",
			}}
			writeErr(w, http.StatusBadRequest, receipt.Error.Message)
			return receipt, false
		}
	} else if !entry.Connection.Kind().IsDatabase() {
		receipt := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
			Code: probe.CodeUnsupportedKind, Message: "这条连接不是数据库连接",
		}}
		writeErr(w, http.StatusBadRequest, receipt.Error.Message)
		return receipt, false
	}
	nodeID = s.opsNodeID(nodeID)
	if nodeID == "" {
		receipt := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
			Code: probe.CodeNodeUnsupported, Message: "没有可用的执行节点：请在请求里指定 node_id",
		}}
		writeErr(w, http.StatusBadRequest, receipt.Error.Message)
		return receipt, false
	}
	if s.ProductState().OpsProbe == nil {
		receipt := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
			Code: probe.CodeNodeUnsupported, Message: "本实例没有远程操作执行通道",
		}}
		writeErr(w, http.StatusServiceUnavailable, receipt.Error.Message)
		return receipt, false
	}
	// Database operations keep the 06 interface contract: the same module-level
	// validation runs before dispatch, so a bad identifier still answers 400.
	// File operations deliberately skip this call: their path rules are the
	// executor's, and the interface forwards the path unchanged.
	if !task.Op.File() {
		if err := task.Validate(); err != nil {
			receipt := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
				Code: probe.CodeInvalid, Message: err.Error(),
			}}
			writeErr(w, http.StatusBadRequest, err.Error())
			return receipt, false
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), opsWait)
	defer cancel()
	receipt, err := s.ProductState().OpsProbe.Run(ctx, nodeID, task)
	if err != nil {
		failure := probe.Receipt{RequestID: task.RequestID, Op: task.Op, Error: &probe.ReceiptError{
			Code: "channel", Message: "远程操作通道失败：" + err.Error(),
		}}
		writeErr(w, http.StatusBadGateway, failure.Error.Message)
		return failure, false
	}
	if receipt.Error != nil && receipt.Error.Code == probe.CodeNodeUnsupported {
		writeErr(w, http.StatusServiceUnavailable, receipt.Error.Message)
		return receipt, false
	}
	return receipt, true
}

func (s *Server) decodeOpsDatabase(w http.ResponseWriter, r *http.Request, target any) bool {
	limit := int64(probe.MaxStatementBytes) + (64 << 10)
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "请求体不能为空")
			return false
		}
		writeErr(w, http.StatusBadRequest, "请求 JSON 无效或过大")
		return false
	}
	return true
}

// opsConnectionRow loads the ledger row and opens its credential. The 404/409
// answers match the probe path; database and file operations share it.
func (s *Server) opsConnectionRow(w http.ResponseWriter, r *http.Request) (opsledger.Entry, ops.Credential, bool) {
	if !s.requireOpsSealer(w, "操作") {
		return opsledger.Entry{}, ops.Credential{}, false
	}
	entry, err := opsledger.Get(s.CaseRoot, r.PathValue("id"))
	switch {
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return opsledger.Entry{}, ops.Credential{}, false
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return opsledger.Entry{}, ops.Credential{}, false
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return opsledger.Entry{}, ops.Credential{}, false
	}
	credential, err := s.ProductState().OpsSealer.Open(entry.ID, entry.Sealed)
	if err != nil {
		writeErr(w, http.StatusConflict, "解封连接凭据失败：实例密钥可能已轮换，请重新登记")
		return opsledger.Entry{}, ops.Credential{}, false
	}
	return entry, credential, true
}

func (s *Server) listOpsQueries(w http.ResponseWriter, r *http.Request) {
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
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "limit 必须是数字")
			return
		}
		limit = value
	}
	records, err := opsledger.Queries(s.CaseRoot, entry.ID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取查询历史失败："+err.Error())
		return
	}
	toggles := make([]opsledger.WriteSwitch, 0, len(entry.WriteSwitches))
	for i := len(entry.WriteSwitches) - 1; i >= 0; i-- {
		toggles = append(toggles, entry.WriteSwitches[i])
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"queries": records, "write_switches": toggles})
}

func catalogTarget(in opsCatalogInput) string {
	target := in.Level
	if in.Database != "" {
		target += " " + in.Database
	}
	if in.Table != "" {
		target += "." + in.Table
	}
	return target
}

func browseTarget(in opsBrowseInput) string {
	switch {
	case in.Database != "" && in.Table != "":
		return in.Database + "." + in.Table
	case in.Table != "":
		return in.Table
	default:
		return in.Database
	}
}

// newOpsTask is the common envelope every remote operation sends: a fresh
// request id, the ledger connection, the unsealed credential and the wait
// bound. Callers add their operation's payload fields.
func newOpsTask(entry opsledger.Entry, credential ops.Credential, op probe.Op) probe.Task {
	return probe.Task{
		RequestID: store.NewID("opreq"), Op: op, NotAfter: time.Now().Add(opsWait),
		Connection: entry.Connection.Spec(),
		Credential: probe.Credential{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		},
	}
}

func (s *Server) opsNodeID(nodeID string) string {
	if nodeID = strings.TrimSpace(nodeID); nodeID != "" {
		return nodeID
	}
	return s.LocalNode
}

func opsDatabaseSummary(entry opsledger.Entry, op string, receipt probe.Receipt) string {
	status := "ok"
	if receipt.Error != nil {
		status = "failed:" + receipt.Error.Code
	} else if receipt.Query != nil {
		if receipt.Query.ReadOnly {
			status = "ok:read"
		} else {
			status = fmt.Sprintf("ok:write affected=%d", receipt.Query.Affected)
		}
	}
	return fmt.Sprintf("%s @%s %s %s -> %s %s",
		collab.OperatorID, time.Now().Format(time.RFC3339), entry.Connection.Kind(), entry.Connection.Address(), op, status)
}
