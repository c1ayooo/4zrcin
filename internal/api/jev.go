package api

// The JEV experience library's HTTP surface: a read-only projection of the
// node's Claim/Reflex library (docs 词义：可复用判断与到什么情况决定什么).
// The library lives on the node and is reached through an open session on it —
// the session id routes, it does not scope. Publishing and compiling stay
// with the model; this endpoint never writes.
//
// Like the guardrail pending read, the answer is a state projection (HTTP 200
// either way): "available" carries the node's own view, "unavailable" carries
// the reason — an unconfigured JEV extension or a session the node does not
// know is an explicit error, never an empty library.

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	jevpb "github.com/c1ayooo/4zrcin/internal/aop/jev"
)

// jevClaimView is one Claim as the console renders it. Type is the node's own
// vocabulary (choice/score/noul).
type jevClaimView struct {
	ID           string   `json:"id"`
	Type         string   `json:"type"`
	Context      string   `json:"context"`
	Options      []string `json:"options,omitempty"`
	SourceTaskID string   `json:"source_task_id,omitempty"`
}

// jevReflexView is one Reflex. Archived is the row's only state: a reflex is
// retired by evidence, and the reason travels with it.
type jevReflexView struct {
	ID            string   `json:"id"`
	When          string   `json:"when,omitempty"`
	Decide        string   `json:"decide,omitempty"`
	Observe       string   `json:"observe,omitempty"`
	ClaimIDs      []string `json:"claim_ids,omitempty"`
	Archived      bool     `json:"archived"`
	ArchiveReason string   `json:"archive_reason,omitempty"`
}

// jevLibraryView is the node's own view of its library: mode and status are
// the node's configuration verdicts (off/auto, ready/off/unavailable), not
// 4zrcin's interpretation.
type jevLibraryView struct {
	Mode     string          `json:"mode"`
	Status   string          `json:"status"`
	Revision string          `json:"revision,omitempty"`
	Learning string          `json:"learning,omitempty"`
	Claims   []jevClaimView  `json:"claims"`
	Reflexes []jevReflexView `json:"reflexes"`
}

type jevLibraryResponse struct {
	// State is "available" (the node answered) or "unavailable" (no session to
	// route by, no host, or the node refused).
	State     string          `json:"state"`
	Reason    string          `json:"reason,omitempty"`
	SessionID string          `json:"session_id,omitempty"`
	CheckedAt time.Time       `json:"checked_at"`
	Attempts  int             `json:"attempts"`
	Library   *jevLibraryView `json:"library,omitempty"`
}

func newJevLibraryView(library *jevpb.GetLibraryResponse) *jevLibraryView {
	out := &jevLibraryView{
		Mode:     library.Mode,
		Status:   library.Status,
		Revision: library.Revision,
		Learning: library.Learning,
		Claims:   make([]jevClaimView, 0, len(library.Claims)),
		Reflexes: make([]jevReflexView, 0, len(library.Reflexes)),
	}
	for _, claim := range library.GetClaims() {
		out.Claims = append(out.Claims, jevClaimView{
			ID: claim.GetId(), Type: claim.GetType().String(), Context: claim.GetContext(),
			Options: claim.GetOptions(), SourceTaskID: claim.GetSourceTaskId(),
		})
	}
	for _, reflex := range library.GetReflexes() {
		out.Reflexes = append(out.Reflexes, jevReflexView{
			ID: reflex.GetId(), When: reflex.GetWhen(), Decide: reflex.GetDecide(), Observe: reflex.GetObserve(),
			ClaimIDs: reflex.GetClaimIds(), Archived: reflex.GetArchived(), ArchiveReason: reflex.GetArchiveReason(),
		})
	}
	return out
}

// translateJevError turns the harness's namespace error into an actionable
// sentence. A node without the jev extension answers UNSUPPORTED_NAMESPACE;
// the operator needs to know why (the jev section is not configured) and how
// to fix it. Every other error passes through unchanged.
func translateJevError(err error) error {
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "unsupported AOP namespace") {
		return fmt.Errorf("节点未启用 JEV：在 cyber.yaml 配置 jev 段后重启宿主")
	}
	return err
}

// readJevLibrary dials the session's node once and reads the library.
func (s *Server) readJevLibrary(ctx context.Context, sessionID string) (*jevLibraryView, string, error) {
	run, _ := s.runForSession(sessionID)
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		return nil, "", errNoHostLink
	}
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("连接宿主失败：%w", err)
	}
	defer conn.Close()
	library, err := conn.Library(ctx, sessionID)
	if err != nil {
		return nil, "", translateJevError(err)
	}
	return newJevLibraryView(library), sessionID, nil
}

// jevLibrary is GET /api/jev/library[?session=]. The session parameter routes
// the read; without one the project's live sessions are tried in order and
// the first node that answers wins (its id is in the response).
func (s *Server) jevLibrary(w http.ResponseWriter, r *http.Request) {
	resp := jevLibraryResponse{CheckedAt: time.Now()}
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	candidates := []string{session}
	if session == "" {
		candidates = s.liveSessions()
	}
	var reasons []string
	for _, candidate := range candidates {
		view, servedBy, err := s.readJevLibrary(r.Context(), candidate)
		resp.Attempts++
		if err == nil {
			resp.State = "available"
			resp.SessionID = servedBy
			resp.Library = view
			break
		}
		reasons = append(reasons, candidate+"："+err.Error())
	}
	switch {
	case resp.State == "available":
	case len(reasons) > 0:
		resp.State = "unavailable"
		resp.Reason = strings.Join(reasons, "；")
	default:
		resp.State = "unavailable"
		resp.Reason = "没有正在进行中的 AOP 会话：经验库在节点上，要有一个在跑的会话才能路由到它；先跑一轮或打开节点终端后再看。"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}
