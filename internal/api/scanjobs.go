package api

// The scan-job HTTP surface (upstream-backlog 11): the operator submits a scan
// to the Hub, watches its state and pulls the archived native artifacts back.
// The Hub does not know projects — the ledger row written before every
// submission is what scopes the list to this project, and the Hub's answers
// are recorded on it verbatim. The hub seam exists so tests run without a
// harness host, like newShellSessionHost does for the webshell routes.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chainreactors/cyber/aop/tool"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/assets"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// scanHub is the slice of the Hub the scan-job routes need.
type scanHub interface {
	SubmitScan(ctx context.Context, in aop.ScanSubmit) (aop.ScanOutcome, error)
	CancelScan(ctx context.Context, requestID, scanID string) (aop.ScanOutcome, error)
	ListScans(ctx context.Context) ([]aop.Scan, error)
	SyncArtifacts(ctx context.Context, afterCursor string) ([]aop.ArtifactDelivery, string, error)
}

// newScanHub dials the project's own Hub: the paired local host, reached the
// same way the node terminal is. Tests replace this var.
var newScanHub = func(s *Server) (scanHub, error) {
	tn, ok := s.Exec.(interface {
		TerminalEndpoint(nodeID string) (baseURL, token, agent string, ok bool)
	})
	if !ok {
		return nil, errors.New("这个实例没有 AOP 宿主，无法下发扫描作业")
	}
	node := s.localNode()
	base, token, _, ok := tn.TerminalEndpoint(node)
	if !ok {
		return nil, fmt.Errorf("节点 %s 没有 AOP 宿主地址，无法下发扫描作业", node)
	}
	return aop.New(base, token), nil
}

// scanJobView is a ledger row as the API shows it. In the list the Hub's live
// state (status/progress/error/updated_at) is overlaid for rows the Hub still
// knows; an unknown-to-hub row keeps its recorded state.
type scanJobView struct {
	ID            string    `json:"id"`
	RequestID     string    `json:"request_id"`
	ScanID        string    `json:"scan_id,omitempty"`
	Target        string    `json:"target"`
	Mode          string    `json:"mode"`
	Verify        *bool     `json:"verify,omitempty"`
	Sniper        bool      `json:"sniper,omitempty"`
	Status        string    `json:"status"`
	Progress      string    `json:"progress,omitempty"`
	Error         string    `json:"error,omitempty"`
	RejectionCode string    `json:"rejection_code,omitempty"`
	SubmittedAt   time.Time `json:"submitted_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func newScanJobView(job model.ScanJob) scanJobView {
	return scanJobView{
		ID: job.ID, RequestID: job.RequestID, ScanID: job.ScanID, Target: job.Target,
		Mode: job.Mode, Verify: job.Verify, Sniper: job.Sniper, Status: job.Status,
		Progress: job.Progress, Error: job.Error, RejectionCode: job.RejectionCode,
		SubmittedAt: job.SubmittedAt, UpdatedAt: job.UpdatedAt,
	}
}

// createScanJob is POST /api/scans. The order is the point: the row exists in
// the ledger before the wire call, so the project's record of "what did we ask
// the Hub to run" survives any crash or refusal.
func (s *Server) createScanJob(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Target string `json:"target"`
		Mode   string `json:"mode"`
		Verify *bool  `json:"verify"`
		Sniper bool   `json:"sniper"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "提交请求 JSON 无效或过大")
		return
	}
	in.Target, in.Mode = strings.TrimSpace(in.Target), strings.TrimSpace(in.Mode)
	if in.Target == "" {
		writeErr(w, http.StatusBadRequest, "需要 target：扫描目标（IP、host 或 http(s) 地址）")
		return
	}
	if in.Mode == "" {
		writeErr(w, http.StatusBadRequest, "需要 mode：quick 或 full")
		return
	}
	hub, err := newScanHub(s)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	requestID := store.NewID("scq")
	// Step 1: the record, before anything is on the wire.
	record, err := s.Store.CreateScanJob(model.ScanJob{
		RequestID: requestID, Target: in.Target, Mode: in.Mode, Verify: in.Verify, Sniper: in.Sniper,
		Status: model.ScanJobStatusSubmitting,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Step 2: the submission. request_id is the Hub's idempotency key, so a
	// retry of the same submission replays instead of doubling the job.
	outcome, submitErr := hub.SubmitScan(r.Context(), aop.ScanSubmit{
		RequestID: requestID, Target: in.Target, Mode: in.Mode,
		Options: aop.ScanOptions{Verify: in.Verify, Sniper: in.Sniper},
	})
	if submitErr != nil {
		var ce *aop.ConnectError
		// An in-band rejection is the Hub's answer: recorded with its code and
		// text, and returned so the operator sees why nothing will run.
		if errors.As(submitErr, &ce) && outcome.Code != "" {
			rejected, updateErr := s.Store.UpdateScanJob(record.ID, func(j *model.ScanJob) {
				j.Status = model.ScanJobStatusRejected
				j.RejectionCode = outcome.Code
				j.Error = outcome.Message
			})
			if updateErr != nil {
				writeErr(w, http.StatusInternalServerError, updateErr.Error())
				return
			}
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": outcome.Message, "code": outcome.Code, "job": newScanJobView(rejected),
			})
			return
		}
		// A transport failure means the answer never came back: the row stays
		// submitting — honest, not a fake queued state.
		writeErr(w, http.StatusBadGateway, submitErr.Error())
		return
	}
	record, err = s.Store.UpdateScanJob(record.ID, func(j *model.ScanJob) {
		j.ScanID = outcome.Scan.ID
		j.Status = outcome.Scan.Status
		j.Progress = outcome.Scan.Progress
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"job": newScanJobView(record)})
}

// listScanJobs is GET /api/scans: this project's rows, merged with the Hub's
// live state where the Hub still knows the scan. The Hub is one read per call;
// when it cannot be reached the ledger's own state is served and hub_error
// carries the reason.
func (s *Server) listScanJobs(w http.ResponseWriter, r *http.Request) {
	rows := s.Store.ListScanJobs()
	live := map[string]aop.Scan{}
	hubErr := ""
	hub, dialErr := newScanHub(s)
	if dialErr != nil {
		hubErr = dialErr.Error()
	} else if scans, listErr := hub.ListScans(r.Context()); listErr != nil {
		hubErr = listErr.Error()
	} else {
		for _, scan := range scans {
			live[scan.ID] = scan
		}
	}
	out := make([]scanJobView, 0, len(rows))
	for _, row := range rows {
		view := newScanJobView(row)
		if scan, ok := live[row.ScanID]; ok {
			view.Status = scan.Status
			view.Progress = scan.Progress
			view.Error = scan.Error
			if !scan.UpdatedAt.IsZero() {
				view.UpdatedAt = scan.UpdatedAt
			}
		}
		out = append(out, view)
	}
	body := map[string]any{"scans": out}
	if hubErr != "" {
		body["hub_error"] = hubErr
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, body)
}

// cancelScanJob is POST /api/scans/{id}/cancel.
func (s *Server) cancelScanJob(w http.ResponseWriter, r *http.Request) {
	record, ok := s.Store.GetScanJob(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个扫描作业："+r.PathValue("id"))
		return
	}
	if record.ScanID == "" {
		writeErr(w, http.StatusConflict, "这个作业还没有被 Hub 接受（状态 "+record.Status+"），没有可取消的扫描")
		return
	}
	hub, err := newScanHub(s)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	outcome, err := hub.CancelScan(r.Context(), store.NewID("scc"), record.ScanID)
	if err != nil {
		var ce *aop.ConnectError
		if errors.As(err, &ce) && outcome.Code != "" {
			// The Hub refused (already finished, not cancelable): an answer,
			// not a transport failure. The row keeps its state.
			writeJSON(w, http.StatusConflict, map[string]any{"error": outcome.Message, "code": outcome.Code})
			return
		}
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	record, err = s.Store.UpdateScanJob(record.ID, func(j *model.ScanJob) {
		j.Status = outcome.Scan.Status
		j.Progress = outcome.Scan.Progress
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"job": newScanJobView(record)})
}

// scanSliceRow is one pulled delivery as it is stored in the job's slice file
// in the case directory: one JSON object per line, only this scan's events.
// It is the durable raw material the view and the asset import both read.
type scanSliceRow struct {
	Cursor   string         `json:"cursor"`
	CallID   string         `json:"call_id"`
	Emitted  time.Time      `json:"emitted_at"`
	Artifact *tool.Artifact `json:"artifact,omitempty"`
	Loot     *tool.Loot     `json:"loot,omitempty"`
}

// scanSlicePath is the job's slice file: cases/.scans/<job id>.jsonl.
func scanSlicePath(s *Server, jobID string) string {
	return filepath.Join(s.CaseRoot, ".scans", jobID+".jsonl")
}

// readScanSliceRows loads the job's slice from the case directory. A missing
// file is an empty slice: nothing has been pulled yet.
func readScanSliceRows(s *Server, jobID string) ([]scanSliceRow, error) {
	file, err := os.Open(scanSlicePath(s, jobID))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer file.Close()
	var rows []scanSliceRow
	sc := bufio.NewScanner(file)
	sc.Buffer(make([]byte, 0, 64<<10), 32<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var row scanSliceRow
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, fmt.Errorf("产物切片有一行无法解码：%w", err)
		}
		rows = append(rows, row)
	}
	return rows, sc.Err()
}

// scanArtifact is one pulled record as the API shows it: the artifact plus the
// Loot marker that shares its result id, when one arrived.
type scanArtifact struct {
	ResultID  string    `json:"result_id"`
	Tool      string    `json:"tool"`
	Kind      string    `json:"kind"`
	Target    string    `json:"target"`
	MediaType string    `json:"media_type,omitempty"`
	Size      int       `json:"size"`
	EmittedAt time.Time `json:"emitted_at"`
	Loot      *scanLoot `json:"loot,omitempty"`
}

type scanLoot struct {
	Priority           string   `json:"priority,omitempty"`
	Description        string   `json:"description,omitempty"`
	Tags               []string `json:"tags,omitempty"`
	VerificationStatus string   `json:"verification_status,omitempty"`
}

// artifactResultID is the record identity the archive carries; a record
// without one (the field is optional upstream) is identified by its content.
func artifactResultID(a *tool.Artifact) string {
	if a.ResultId != "" {
		return a.ResultId
	}
	return a.Target + "\x00" + string(a.Data)
}

// scanArtifactViews folds the slice rows into artifact rows, merging each Loot
// marker onto the record it judges, oldest first.
func scanArtifactViews(rows []scanSliceRow) []scanArtifact {
	byResult := map[string]*scanArtifact{}
	var order []string
	for _, row := range rows {
		switch {
		case row.Artifact != nil:
			id := artifactResultID(row.Artifact)
			if _, seen := byResult[id]; !seen {
				order = append(order, id)
				byResult[id] = &scanArtifact{
					ResultID: id, Tool: row.Artifact.Tool, Kind: row.Artifact.Kind,
					Target: row.Artifact.Target, MediaType: row.Artifact.MediaType,
					Size: len(row.Artifact.Data), EmittedAt: row.Emitted,
				}
			}
		case row.Loot != nil:
			if item, ok := byResult[row.Loot.ResultId]; ok && item.Loot == nil {
				item.Loot = &scanLoot{
					Priority: row.Loot.Priority, Description: row.Loot.Description,
					Tags: row.Loot.Tags, VerificationStatus: row.Loot.VerificationStatus,
				}
			}
		}
	}
	out := make([]scanArtifact, 0, len(order))
	for _, id := range order {
		out = append(out, *byResult[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].EmittedAt.Before(out[j].EmittedAt) })
	return out
}

// appendScanSlice writes one delivery to the job's slice, skipping a cursor
// already on disk (a pull that replays after a crash writes nothing twice).
func appendScanSlice(s *Server, jobID string, delivery aop.ArtifactDelivery) (bool, error) {
	existing, err := readScanSliceRows(s, jobID)
	if err != nil {
		return false, err
	}
	for _, row := range existing {
		if row.Cursor == delivery.Cursor {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(scanSlicePath(s, jobID)), 0o700); err != nil {
		return false, err
	}
	line, err := json.Marshal(scanSliceRow{
		Cursor: delivery.Cursor, CallID: delivery.CallID, Emitted: delivery.EmittedAt,
		Artifact: delivery.Artifact, Loot: delivery.Loot,
	})
	if err != nil {
		return false, err
	}
	file, err := os.OpenFile(scanSlicePath(s, jobID), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return false, err
	}
	defer file.Close()
	_, err = file.Write(append(line, '\n'))
	return true, err
}

// Pull cap: one sync walks at most this many archive pages. The Hub serves the
// archive in fixed batches; a sync that hits the cap leaves the remaining
// cursor untouched, so the next pull resumes instead of losing events.
const maxScanArtifactPages = 20

// syncScanJobArtifacts pulls new archive pages for one job: POST
// /api/scans/{id}/artifacts. Deliveries for other scans advance the cursor but
// are not recorded; this scan's land in the case-dir slice.
func (s *Server) syncScanJobArtifacts(w http.ResponseWriter, r *http.Request) {
	record, ok := s.Store.GetScanJob(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个扫描作业："+r.PathValue("id"))
		return
	}
	if record.ScanID == "" {
		writeErr(w, http.StatusConflict, "这个作业还没有被 Hub 接受（状态 "+record.Status+"），没有产物可拉")
		return
	}
	hub, err := newScanHub(s)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	cursor := record.ArtifactCursor
	for page := 0; page < maxScanArtifactPages; page++ {
		deliveries, next, err := hub.SyncArtifacts(r.Context(), cursor)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		if len(deliveries) == 0 {
			break
		}
		for _, delivery := range deliveries {
			if delivery.CallID != record.ScanID {
				continue
			}
			if _, err := appendScanSlice(s, record.ID, delivery); err != nil {
				writeErr(w, http.StatusInternalServerError, "写入产物切片失败："+err.Error())
				return
			}
		}
		if next == cursor {
			break
		}
		cursor = next
	}
	if cursor != record.ArtifactCursor {
		if _, err := s.Store.UpdateScanJob(record.ID, func(j *model.ScanJob) { j.ArtifactCursor = cursor }); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	artifacts, err := readScanSliceRows(s, record.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": scanArtifactViews(artifacts)})
}

// listScanJobArtifacts is GET /api/scans/{id}/artifacts: the pulled records
// from the case-dir slice, without touching the Hub.
func (s *Server) listScanJobArtifacts(w http.ResponseWriter, r *http.Request) {
	record, ok := s.Store.GetScanJob(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个扫描作业："+r.PathValue("id"))
		return
	}
	rows, err := readScanSliceRows(s, record.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": scanArtifactViews(rows)})
}

// importScanJobAssets is POST /api/scans/{id}/import: the pulled gogo service
// records are exactly the format the asset import reads (one JSON object per
// line: ip/port/protocol/status/title/…), so they become evidence plus
// service/host facts through the existing importer.
func (s *Server) importScanJobAssets(w http.ResponseWriter, r *http.Request) {
	record, ok := s.Store.GetScanJob(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个扫描作业："+r.PathValue("id"))
		return
	}
	if record.ScanID == "" {
		writeErr(w, http.StatusConflict, "这个作业还没有被 Hub 接受（状态 "+record.Status+"）")
		return
	}
	rows, err := readScanSliceRows(s, record.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	seen := map[string]bool{}
	var b strings.Builder
	records := 0
	for _, row := range rows {
		if row.Artifact == nil || row.Artifact.Tool != "gogo" || row.Artifact.Kind != "service" {
			continue
		}
		id := artifactResultID(row.Artifact)
		if seen[id] {
			continue
		}
		seen[id] = true
		b.Write(row.Artifact.Data)
		b.WriteByte('\n')
		records++
	}
	if records == 0 {
		writeErr(w, http.StatusUnprocessableEntity, "这次作业没有可导入为资产的 gogo 服务记录（拉到的是 "+scanSliceSummary(rows)+"）")
		return
	}
	dir := filepath.Join(s.CaseRoot, ".scans")
	path := filepath.Join(dir, record.ID+"-assets.jsonl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	im := &assets.Importer{Store: s.Store, CaseRoot: s.CaseRoot}
	res, err := im.Import(path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, res)
}

// scanSliceSummary names what a pull did record, for the "nothing to import"
// answer.
func scanSliceSummary(rows []scanSliceRow) string {
	if len(rows) == 0 {
		return "什么也没拉到"
	}
	kinds := map[string]int{}
	for _, row := range rows {
		if row.Artifact != nil {
			kinds[row.Artifact.Tool+"/"+row.Artifact.Kind]++
		}
	}
	parts := make([]string, 0, len(kinds))
	for kind, n := range kinds {
		parts = append(parts, fmt.Sprintf("%s ×%d", kind, n))
	}
	sort.Strings(parts)
	return strings.Join(parts, "、")
}
