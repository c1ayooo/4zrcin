package api

// 旁路提问的项目面（docs/04-unified-console.md「旁路提问」）：对一个正在跑
// 的执行会话，操作员基于「此刻的会话上下文快照」单独问一句模型；问答不进
// 主线、不打断主线。外壳是预算的唯一主人——每个执行 run（每次派发）一个
// 次数预算，续跑或重试是新预算（实例设置「旁路提问次数」，0 关闭，默认 10，
// 成本停手线不是判定）；读计数、判定、拨号与追加在同一条 per-run 锁里，
// 并发请求不会突破预算、版本不会重复。问答记录随项目落盘（每个 run 一份
// 追加 JSONL，照 notify-deliveries.jsonl 的做法：追加 O(1)，崩溃只少最后
// 半行；崩溃留下的撕行在下一条追加时先补上换行尾），历史由外壳传给引擎。
// 转发通道照 JEV 库/审批待办：会话 id 经
// runForSession 定位 run，hostForNode 拨该节点的 AOP 端点，命名空间请求
// 一次一答。
//
// 两条路由都是操作员专用：harness 会话（指挥官/执行者）403，照审批记录。
// 错误码：会话不存在 404；缺 ask 400（外壳自构请求的防御分支）；引擎的上下
// 文预算错误 413、回答被输出上限截断 422（都不是次数问题——429 只留给次数
// 预算）；会话没配模型 409；节点在时限内没有完成 500（单独的超时文案）；其
// 余 500 带「旁路提问失败：」前缀。类别来自节点拒绝的结构化 code
// （SIDE_QUESTION_*，节点 extension.go 按 errors.Is 哨兵分派），
// classifySideQuestionError 按 code 分支，不匹配文案；节点原文照旧原样透出。

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
)

// sideQuestionHistoryLimit is how many earlier exchanges the shell replays to
// the engine. The engine folds them into the request's input budget (its own
// stop line), so the limit only has to cover an operator's back-and-forth
// without crowding the snapshot out: 10 recent exchanges is the balance the
// ARTEX-side method draws (its cap is 20 on a budget that also carries the
// whole snapshot); 10 keeps the replay under a quarter of a typical window.
const sideQuestionHistoryLimit = 10

// SideQuestionRecord is one appended Q&A row (one JSON line).
type SideQuestionRecord struct {
	// Version is the 1-based ordinal inside this session's file: the replay
	// order is the file order, and the version survives pagination-free reads.
	Version            int    `json:"version"`
	At                 string `json:"at"`
	Question           string `json:"question"`
	Answer             string `json:"answer"`
	OmittedToolResults int64  `json:"omitted_tool_results"`
	InputTokens        uint64 `json:"input_tokens"`
	OutputTokens       uint64 `json:"output_tokens"`
	TotalTokens        uint64 `json:"total_tokens"`
}

type sideQuestionAskResponse struct {
	// Record is the persisted row itself (server-computed version and time) —
	// the console appends it directly instead of deriving a version locally.
	Record             SideQuestionRecord `json:"record"`
	Text               string             `json:"text"`
	OmittedToolResults int64              `json:"omitted_tool_results"`
	InputTokens        uint64             `json:"input_tokens"`
	OutputTokens       uint64             `json:"output_tokens"`
	TotalTokens        uint64             `json:"total_tokens"`
	Remaining          int                `json:"remaining"`
}

type sideQuestionListResponse struct {
	Items     []SideQuestionRecord `json:"items"`
	Remaining int                  `json:"remaining"`
	Quota     int                  `json:"quota"`
}

// sideQuestionQuota is the effective per-session quota; a nil link (bare test
// server) answers the factory default so a missing settings store does not
// silently close the feature.
func (s *Server) sideQuestionQuota() int {
	if s.SideQuestionQuota == nil {
		return 10
	}
	return s.SideQuestionQuota()
}

// sideQuestionRecordsDir is <case root>/.zrcin/side-questions: the records
// belong to the engagement and leave with its export like the rest of .zrcin.
func (s *Server) sideQuestionRecordsDir() string {
	return filepath.Join(s.CaseRoot, ".zrcin", "side-questions")
}

func (s *Server) sideQuestionRecordsPath(runID string) string {
	return filepath.Join(s.sideQuestionRecordsDir(), runID+".jsonl")
}

// readSideQuestionRecords returns the session's records oldest first. A
// missing file is zero history, not an error; a torn last line is skipped the
// same way the delivery log reads its own appends.
func (s *Server) readSideQuestionRecords(runID string) []SideQuestionRecord {
	f, err := os.Open(s.sideQuestionRecordsPath(runID))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []SideQuestionRecord
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var record SideQuestionRecord
		if json.Unmarshal(line, &record) != nil || record.Version <= 0 {
			continue
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

func (s *Server) appendSideQuestionRecord(runID string, record *SideQuestionRecord) error {
	previous := s.readSideQuestionRecords(runID)
	// version 取已读记录里的最大版本号加一，不是行数加一（丙-3）：撕行与
	// 胶住的残行会吞掉版本号——行数数不到它，按行数算会把同一个版本再发
	// 一次，前端列表的 key 也随之撞车。
	next := 0
	for _, prior := range previous {
		if prior.Version > next {
			next = prior.Version
		}
	}
	record.Version = next + 1
	record.At = time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.MkdirAll(s.sideQuestionRecordsDir(), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.sideQuestionRecordsPath(runID), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// 撕行修复（丙-3 的另一半）：崩溃留下的撕行没有换行尾，直接追加会把
	// 新记录胶进残行、读侧两行一起丢。文件不以换行结尾就先补一个；补不了
	// （读末字节失败）就维持原追加行为。
	if info, err := f.Stat(); err == nil && info.Size() > 0 {
		var last [1]byte
		if _, err := f.ReadAt(last[:], info.Size()-1); err == nil && last[0] != '\n' {
			_, _ = f.Write([]byte("\n"))
		}
	}
	_, err = f.Write(append(line, '\n'))
	return err
}

// sideQuestionCompletionTimeout bounds one side-question exchange (dial plus
// the node's one completion). Without it a hung node holds the per-run lock
// forever and every later ask for that run queues behind it (丙-4). Same cap
// as the host's own face: harness pkg/web/service/4zsidequestion.go 的
// sideQuestionTimeout，同为一次旁路 completion 的等待。
const sideQuestionCompletionTimeout = 120 * time.Second

// sideQuestionTimeout is the effective bound; New() sets the field, a bare
// Server literal falls back to the constant so the ask path never runs
// without one.
func (s *Server) sideQuestionTimeout() time.Duration {
	if s.SideQuestionTimeout > 0 {
		return s.SideQuestionTimeout
	}
	return sideQuestionCompletionTimeout
}

// sideQuestionMu serializes one run's ask loop: the quota check and the
// record append must sit in the same critical section as the (long) model
// dial, or two concurrent asks both read the same count, both pass, and the
// budget breaks (U1). Per run — different runs must not block each other.
func (s *Server) sideQuestionMu(runID string) func() {
	s.sideQuestionMus.Lock()
	defer s.sideQuestionMus.Unlock()
	if s.sideQuestionLocks == nil {
		s.sideQuestionLocks = map[string]*sync.Mutex{}
	}
	mu, ok := s.sideQuestionLocks[runID]
	if !ok {
		mu = &sync.Mutex{}
		s.sideQuestionLocks[runID] = mu
	}
	mu.Lock()
	return mu.Unlock
}

// sideQuestionAsk is POST /api/sessions/{id}/side-question.
func (s *Server) sideQuestionAsk(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) || IsReviewerSurface(r.Context()) {
		writeErr(w, http.StatusForbidden, "旁路提问是操作员的功能")
		return
	}
	var body struct {
		Question string `json:"question"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	question := strings.TrimSpace(body.Question)
	if question == "" {
		writeErr(w, http.StatusBadRequest, "question 不能为空")
		return
	}
	sessionID := r.PathValue("id")
	run, ok := s.runForSession(sessionID)
	if !ok {
		writeErr(w, http.StatusNotFound, "会话不存在或不在本机节点上")
		return
	}
	// U1：计数读取、预算判定、模型拨号（长）与记录追加在同一临界区——拿到
	// 锁后重新读计数再判定，两个并发提问不可能同时通过预算。
	unlock := s.sideQuestionMu(run.ID)
	defer unlock()

	quota := s.sideQuestionQuota()
	records := s.readSideQuestionRecords(run.ID)
	if quota <= 0 {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error": "旁路提问已关闭：每个执行 run 的次数预算为 0", "remaining": 0,
		})
		return
	}
	if len(records) >= quota {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":     "旁路提问次数已用完",
			"remaining": 0,
		})
		return
	}
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "没有可用模型：会话所在节点未连接",
		})
		return
	}
	// 完成上限（丙-4）：这次问答（连接+completion）整体受限，挂住的节点在
	// 时限内被收掉，per-run 锁随 defer unlock 释放，后续提问不会排死。
	ctx, cancel := context.WithTimeout(r.Context(), s.sideQuestionTimeout())
	defer cancel()
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "没有可用模型：连接宿主失败：" + err.Error(),
		})
		return
	}
	defer conn.Close()
	// Replay the most recent exchanges, oldest first.
	replayFrom := len(records) - sideQuestionHistoryLimit
	if replayFrom < 0 {
		replayFrom = 0
	}
	history := make([]aop.SideQuestionExchange, 0, len(records)-replayFrom)
	for _, record := range records[replayFrom:] {
		history = append(history, aop.SideQuestionExchange{
			Question: record.Question, Answer: record.Answer,
		})
	}
	answer, err := conn.AskSideQuestion(ctx, sessionID, question, history)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeErr(w, http.StatusInternalServerError, "旁路提问超时：节点没有在时限内完成这次问答，请稍后重试")
			return
		}
		status, message := classifySideQuestionError(err)
		writeErr(w, status, message)
		return
	}
	record := SideQuestionRecord{
		Question:           question,
		Answer:             answer.Text,
		OmittedToolResults: answer.OmittedToolResults,
		InputTokens:        answer.InputTokens,
		OutputTokens:       answer.OutputTokens,
		TotalTokens:        answer.TotalTokens,
	}
	if err := s.appendSideQuestionRecord(run.ID, &record); err != nil {
		writeErr(w, http.StatusInternalServerError, "旁路问答记录写入失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sideQuestionAskResponse{
		Record:             record,
		Text:               record.Answer,
		OmittedToolResults: record.OmittedToolResults,
		InputTokens:        record.InputTokens,
		OutputTokens:       record.OutputTokens,
		TotalTokens:        record.TotalTokens,
		Remaining:          quota - len(records) - 1,
	})
}

// sideQuestionList is GET /api/sessions/{id}/side-questions.
func (s *Server) sideQuestionList(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) || IsReviewerSurface(r.Context()) {
		writeErr(w, http.StatusForbidden, "旁路提问是操作员的功能")
		return
	}
	sessionID := r.PathValue("id")
	run, ok := s.runForSession(sessionID)
	if !ok {
		writeErr(w, http.StatusNotFound, "会话不存在或不在本机节点上")
		return
	}
	records := s.readSideQuestionRecords(run.ID)
	if records == nil {
		records = []SideQuestionRecord{}
	}
	remaining := 0
	if quota := s.sideQuestionQuota(); quota > len(records) {
		remaining = quota - len(records)
	}
	writeJSON(w, http.StatusOK, sideQuestionListResponse{
		Items:     records,
		Remaining: remaining,
		Quota:     s.sideQuestionQuota(),
	})
}

// classifySideQuestionError maps the node's namespace refusals onto the
// endpoint's contract by the structured code the refusal carries (sideq-s2) —
// no message-text matching anywhere. The node's own reason travels verbatim
// inside the refusal's text. The context-budget code is 413, not 429: it is
// not a quota problem, retrying unchanged will not help, and the frontend
// treats 429 as the per-run count running out. An output-cap answer is 422
// (retrying unchanged reproduces the truncation), a provider-less session is
// 409, a session the node does not know is 404; everything else — including
// SIDE_QUESTION_FAILED and plain transport errors — is 500 with the generic
// prefix. Nothing is reworded into a different class.
func classifySideQuestionError(err error) (int, string) {
	var refusal *aop.Refusal
	if errors.As(err, &refusal) {
		switch refusal.Code {
		case "SIDE_QUESTION_NOT_FOUND":
			return http.StatusNotFound, err.Error()
		case "INVALID_ARGUMENT":
			// 缺 ask 的防御分支（丙-1）：外壳自构请求必带 ask，实际不可达；
			// 一旦到达就与宿主 REST 面同样回 400。
			return http.StatusBadRequest, err.Error()
		case "SIDE_QUESTION_BUDGET":
			return http.StatusRequestEntityTooLarge, err.Error()
		case "SIDE_QUESTION_OUTPUT_LIMIT":
			return http.StatusUnprocessableEntity, err.Error()
		case "SIDE_QUESTION_NO_PROVIDER":
			return http.StatusConflict, err.Error()
		}
	}
	return http.StatusInternalServerError, "旁路提问失败：" + err.Error()
}
