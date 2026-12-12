package api

// The console assistant round (docs/04).
//
// The commander session runs in assistant mode: the operator's message opens
// a detached model round (M4) whose reply streams into a run journal as
// message_delta events while the model generates, so the conversation is the
// ledger — the same journal every other surface reads. Suggestions are
// created as draft intents; adopting one is the operator's separate, explicit
// action (adoptIntent). Nothing here dispatches, and nothing here writes facts.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aopexec"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
)

// ModelClient builds the one-shot client for a console round. nil (tests, no
// settings) makes the endpoint answer 503 model_not_configured instead of
// pretending to think.
// Set by the hub from instance settings; see cmd/zrcin/hub.go.

type consoleAttachment struct {
	// Path is case-root relative, forward slashes, as returned by
	// POST /api/uploads. Anything outside the case root is refused.
	Path  string `json:"path"`
	Name  string `json:"name,omitempty"`
	MIME  string `json:"mime,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
}

type consoleMessageRequest struct {
	Text           string              `json:"text"`
	Attachments    []consoleAttachment `json:"attachments,omitempty"`
	IdempotencyKey string              `json:"idempotency_key,omitempty"`
}

type consoleDraftSource struct {
	Kind string `json:"kind"` // fact | evidence | doc | thread | intent
	Ref  string `json:"ref"`
}

// consoleDraftSchema is the structured part of the assistant's reply. A draft
// without acceptance criteria or sources is not a suggestion the operator can
// act on, so the whole drafts payload is refused (reply still renders) rather
// than silently repaired.
type consoleDraftSchema struct {
	Title      string               `json:"title"`
	Goal       string               `json:"goal,omitempty"`
	Acceptance []string             `json:"acceptance"`
	Sources    []consoleDraftSource `json:"sources"`
}

type consoleReplySchema struct {
	Reply  string               `json:"reply"`
	Drafts []consoleDraftSchema `json:"drafts,omitempty"`
}

// adoptIntent is the operator's confirm on a draft, and that confirm is a
// dispatch: the intent is queued and started in the same request. A draft whose premise is
// absent or withdrawn (written before the round checked, or retracted since)
// is refused the same way the registration endpoint refuses it, instead of
// reaching the queue and failing when a dispatch prepares its input.
func (s *Server) adoptIntent(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if in, ok := s.Store.GetIntent(id); ok && in.Status == model.StatusDraft {
		if _, code, message := unmountableFactRef(s.Store, in.FromFactIDs); code != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": message, "code": code})
			return
		}
	}
	in, err := s.Store.AdoptIntent(id, collab.OperatorID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "intent_not_draft"})
		return
	}
	// The confirm is the operator's dispatch decision — the same act as pressing
	// run — so it starts now instead of waiting for a commander round. A refused
	// start (no slot, project paused) leaves the confirmed intent queued; the
	// scheduler runs it when the refusal lifts.
	runID, startErr := s.StartRun(id)
	if startErr != nil {
		writeJSON(w, http.StatusOK, map[string]any{"intent": in, "dispatched": false, "reason": startErr.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"intent": in, "dispatched": true, "run_id": runID})
}

// dropIntent is the operator's rejection of a suggestion: the second exit from
// draft, persisted in the ledger as dropped so a reload cannot resurrect the
// draft (docs/04).
func (s *Server) dropIntent(w http.ResponseWriter, r *http.Request) {
	in, err := s.Store.DropIntent(r.PathValue("id"), collab.OperatorID)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "intent_not_draft"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"intent": in})
}

// nowStamp stamps journal events in UTC RFC3339Nano so a round's time-to-first
// token and total duration are measurable from the journal alone (docs/04 §4).
func nowStamp() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func (s *Server) consoleMessage(w http.ResponseWriter, r *http.Request) {
	var req consoleMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "请求体不是合法 JSON："+err.Error())
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeErr(w, 400, "消息内容不能为空")
		return
	}
	attBlock, images, err := s.attachmentPromptBlock(req.Attachments)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "attachment_invalid"})
		return
	}
	runID, code, err := s.startConsoleRound(req.Text, attBlock, images)
	switch code {
	case "model_not_configured":
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": code})
		return
	}
	if err != nil {
		writeErr(w, 500, "创建助手回合失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": runID})
}

// startConsoleRound 是控制台助手回合的唯一入口：HTTP 与 IM 网关都从这里开
// 回合，回复、错误与草案统一落在 run journal 里，不另造一条对话链。
func (s *Server) startConsoleRound(text, attBlock string, images []modelclient.Image) (string, string, error) {
	client, err := s.newRoundClient()
	if err != nil {
		return "", "model_not_configured", err
	}
	// The round is an ordinary run: same journal, same stream, same usage
	// accounting. Purpose "console" keeps it out of dispatch grouping without
	// hiding it from the events endpoints.
	run, err := s.Store.AddRun(model.Run{Node: "local", Purpose: "console", ContextWindow: s.ModelContext()})
	if err != nil {
		return "", "", err
	}
	logPath := filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return "", "", err
	}
	j, err := s.openJournal(run.ID, logPath)
	if err != nil {
		return "", "", err
	}
	_ = j.append(map[string]any{
		"kind":           "input",
		"prompt_section": "console_round",
		"at":             nowStamp(),
		"text":           text + attBlock,
	})
	// The round runs detached (docs/04 M4): the reply streams into the journal
	// as the model generates it, and the run's SSE stream carries every delta
	// live. The POST answers with the run id immediately — the reply, model
	// failures and draft registrations are journal events, not response fields.
	userPrompt := s.consoleRoundPrompt(text, attBlock)
	go s.runConsoleRound(run.ID, j, client, userPrompt, images)
	return run.ID, "", nil
}

// StartConsoleRound 给实例级入口（IM 网关）开一个纯文本助手回合。
func (s *Server) StartConsoleRound(text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("消息内容不能为空")
	}
	runID, _, err := s.startConsoleRound(text, "", nil)
	return runID, err
}

type ConsoleTurnResult struct {
	Reply    string
	DraftIDs []string
}

// AwaitConsoleRound 从 journal 读一次助手回合的终态。IM 网关等它拿到回复
// 与草案 id，再发回聊天；没有消息就一直等到 deadline，不编造答复。
func (s *Server) AwaitConsoleRound(runID string, timeout time.Duration) (ConsoleTurnResult, error) {
	var out ConsoleTurnResult
	if !isPlainID(runID) {
		return out, fmt.Errorf("非法的 run id")
	}
	deadline := time.Now().Add(timeout)
	for {
		events, _, err := readRunEventTail(s.DataDir, runID, 2000)
		if err != nil && !os.IsNotExist(err) {
			return out, err
		}
		done := false
		for _, raw := range events {
			var e struct {
				Kind      string   `json:"kind"`
				Role      string   `json:"role"`
				Text      string   `json:"text"`
				IntentIDs []string `json:"intent_ids"`
			}
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			switch e.Kind {
			case "message":
				if e.Role == "assistant" {
					out.Reply = e.Text
					done = true
				}
			case "console_drafts":
				out.DraftIDs = append(out.DraftIDs, e.IntentIDs...)
			case "error":
				return out, fmt.Errorf("%s", e.Text)
			}
		}
		if done {
			return out, nil
		}
		if !time.Now().Before(deadline) {
			return out, fmt.Errorf("助手回合在 %s 内没有给出回复", timeout)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// runConsoleRound is the detached body of one console assistant round. It
// owns the journal from here on: every outcome — reply, failure, drafts —
// lands in it, and closing it is this function's last act. images are the
// operator's image attachments, already validated and read; they ride the
// user message as inline image parts.
func (s *Server) runConsoleRound(runID string, j *runJournal, client *modelclient.Client, userPrompt string, images []modelclient.Image) {
	defer s.closeJournal(runID)
	appendLine := func(v map[string]any) {
		_ = j.append(v)
	}

	userMsg := modelclient.Message{Role: "user", Content: userPrompt}
	for _, img := range images {
		image := img
		userMsg.Parts = append(userMsg.Parts, modelclient.Part{Image: &image})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	scanner := newReplyStreamScanner()
	result, err := client.ChatStream(ctx, []modelclient.Message{
		{Role: "system", Content: consoleSystemPrompt},
		userMsg,
	}, func(chunk string) {
		if text := scanner.feed(chunk); text != "" {
			appendLine(map[string]any{"kind": "message_delta", "at": nowStamp(), "text": text})
		}
	})
	if err != nil {
		appendLine(map[string]any{"kind": "error", "at": nowStamp(), "text": "模型调用失败：" + err.Error()})
		if _, updateErr := s.Store.UpdateRun(runID, func(m *model.Run) { m.Status = model.RunFailed }); updateErr != nil {
			appendLine(map[string]any{"kind": "warning", "text": "回合状态登记失败：" + updateErr.Error()})
		}
		return
	}

	reply, drafts, normalized, draftErr := parseConsoleReply(result.Content)
	// The final message consolidates what the deltas streamed; parseConsoleReply
	// is the authority for what the assistant said.
	appendLine(map[string]any{"kind": "message", "role": "assistant", "at": nowStamp(), "text": reply})
	if normalized {
		// Only JSON syntax outside string values was rewritten; the words the
		// assistant wrote are untouched. Say so instead of letting the repair
		// hide that the model broke the contract.
		appendLine(map[string]any{"kind": "warning", "text": "助手输出使用了全角结构标点，已按 JSON 语法解析；回复与草案文本未改动"})
	}
	if draftErr != nil {
		appendLine(map[string]any{"kind": "warning", "text": "意图建议未采纳：助手输出不符合草案结构（" + draftErr.Error() + "）"})
	}
	created := make([]model.Intent, 0, len(drafts))
	var draftIDs []string
	for _, d := range drafts {
		in := d.toIntent()
		// A fact source mounts as a premise. One the ledger does not have can
		// never be dispatched — the run fails while preparing its input — so the
		// draft is refused here, as the registration endpoint refuses such an
		// intent, and the refusal names the id in the journal.
		if _, _, message := unmountableFactRef(s.Store, in.FromFactIDs); message != "" {
			appendLine(map[string]any{"kind": "warning", "at": nowStamp(), "text": "草案登记失败：" + d.Title + "：" + message})
			continue
		}
		in, err := s.Store.CreateIntent(in)
		if err != nil {
			appendLine(map[string]any{"kind": "warning", "at": nowStamp(), "text": "草案登记失败：" + d.Title + "：" + err.Error()})
			continue
		}
		created = append(created, in)
		draftIDs = append(draftIDs, in.ID)
	}
	if len(draftIDs) > 0 {
		appendLine(map[string]any{"kind": "console_drafts", "at": nowStamp(), "intent_ids": draftIDs})
	}
	// A stream that reported no usage leaves no usage event: recording zeros
	// would invent accounting the provider never stated.
	if result.Usage.TotalTokens > 0 {
		appendLine(map[string]any{
			"kind":          "usage",
			"input_tokens":  result.Usage.PromptTokens,
			"output_tokens": result.Usage.CompletionTokens,
			"total_tokens":  result.Usage.TotalTokens,
		})
	}
	if _, err := s.Store.UpdateRun(runID, func(m *model.Run) {
		m.Status = model.RunDone
		m.EndedAt = func() *time.Time { t := time.Now(); return &t }()
	}); err != nil {
		appendLine(map[string]any{"kind": "warning", "text": "回合收尾失败：" + err.Error()})
	}
}

// toIntent turns a schema draft into a draft intent. Fact-kind sources mount
// as premise facts; every other kind (evidence, doc, thread, intent) rides in
// the description as provenance, because the ledger's fact graph only knows
// facts.
func (d consoleDraftSchema) toIntent() model.Intent {
	in := model.Intent{
		Title:       strings.TrimSpace(d.Title),
		Description: strings.TrimSpace(d.Goal),
		Status:      model.StatusDraft,
		CreatedBy:   collab.OperatorID + "_assistant",
	}
	var facts []string
	var docLines []string
	for _, src := range d.Sources {
		ref := strings.TrimSpace(src.Ref)
		if ref == "" {
			continue
		}
		if src.Kind == "fact" {
			facts = append(facts, ref)
			continue
		}
		docLines = append(docLines, src.Kind+": "+ref)
	}
	in.FromFactIDs = facts
	if len(docLines) > 0 {
		in.Description = strings.TrimSpace(in.Description + "\n来源：" + strings.Join(docLines, "；"))
	}
	if len(d.Acceptance) > 0 {
		in.Description = strings.TrimSpace(in.Description + "\n验收标准：\n- " + strings.Join(d.Acceptance, "\n- "))
	}
	return in
}

func (s *Server) newRoundClient() (*modelclient.Client, error) {
	if s.ModelClient == nil {
		return nil, fmt.Errorf("模型未配置")
	}
	return s.ModelClient()
}

// attachmentPromptBlock validates upload paths and inlines readable content.
// Text attachments ride in the prompt (bounded); images become the round's
// inline image parts (the model sees the bytes, the block only names them);
// other binaries are named only — the assistant may cite the path, it may not
// pretend to have seen the bytes. The same image path attached twice rides
// once.
func (s *Server) attachmentPromptBlock(atts []consoleAttachment) (string, []modelclient.Image, error) {
	if len(atts) == 0 {
		return "", nil, nil
	}
	var b strings.Builder
	var images []modelclient.Image
	seen := map[string]bool{}
	b.WriteString("\n\n## 操作员附件\n")
	for _, a := range atts {
		clean := filepath.Clean(a.Path)
		if !filepath.IsLocal(clean) || strings.HasPrefix(clean, "..") {
			return "", nil, fmt.Errorf("附件路径 %q 必须是案例目录内的相对路径", a.Path)
		}
		abs := filepath.Join(s.CaseRoot, filepath.FromSlash(clean))
		root := filepath.Clean(s.CaseRoot)
		if abs != root && !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
			return "", nil, fmt.Errorf("附件 %q 超出案例目录", a.Path)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", nil, fmt.Errorf("附件 %q 不存在", a.Path)
		}
		if info.Size() > aopexec.MaxMediaBytes {
			return "", nil, fmt.Errorf("附件 %q 超过单文件大小上限", a.Path)
		}
		name := a.Name
		if name == "" {
			name = filepath.Base(clean)
		}
		mime := strings.ToLower(strings.TrimSpace(a.MIME))
		if strings.HasPrefix(mime, "image/") {
			// 同一张图只带一次：重复引用同一附件路径不重复入请求。
			if seen[clean] {
				fmt.Fprintf(&b, "\n- %s（与前一条同一文件，图像只附带一次）\n", name)
				continue
			}
			seen[clean] = true
			data, err := os.ReadFile(abs)
			if err != nil {
				return "", nil, fmt.Errorf("读取附件 %q 失败：%w", a.Path, err)
			}
			images = append(images, modelclient.Image{MIME: strings.TrimSpace(a.MIME), Data: data})
			fmt.Fprintf(&b, "\n- %s（%s，%d 字节；已作为图像内容附带）\n", name, mimeOrUnknown(a.MIME), info.Size())
			continue
		}
		if isTextAttachment(a.MIME, clean) {
			data, err := os.ReadFile(abs)
			if err != nil {
				return "", nil, fmt.Errorf("读取附件 %q 失败：%w", a.Path, err)
			}
			text := string(data)
			const maxInline = 256 * 1024
			if len(text) > maxInline {
				text = text[:maxInline] + "\n…（超过 256KiB，已截断）"
			}
			fmt.Fprintf(&b, "\n### %s\n```text\n%s\n```\n", name, text)
		} else {
			fmt.Fprintf(&b, "\n- %s（%s，%d 字节；二进制内容未读取，只能按路径引用）\n", name, mimeOrUnknown(a.MIME), info.Size())
		}
	}
	return b.String(), images, nil
}

func isTextAttachment(mime, path string) bool {
	m := strings.ToLower(mime)
	if strings.HasPrefix(m, "text/") ||
		strings.Contains(m, "json") || strings.Contains(m, "yaml") || strings.Contains(m, "xml") {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json", ".yaml", ".yml", ".txt", ".md", ".log", ".csv", ".xml", ".html", ".conf", ".ini", ".toml":
		return true
	}
	return false
}

func mimeOrUnknown(m string) string {
	if strings.TrimSpace(m) == "" {
		return "mime 未知"
	}
	return m
}

// parseConsoleReply extracts the structured payload. The model may wrap the
// JSON in prose or fences; a payload that cannot be parsed, or whose drafts
// lack acceptance/sources, degrades to a plain reply with no suggestions —
// the operator still sees what the assistant said, nothing is invented.
//
// A Chinese IME sometimes puts a full-width comma or colon between JSON
// fields. That is a syntax slip, not content, so normalizeJSONStructure
// rewrites only punctuation outside string literals; every character the
// assistant wrote inside a string stays byte-for-byte. The bool reports that
// rewrite so the round can leave a visible warning.
func parseConsoleReply(content string) (string, []consoleDraftSchema, bool, error) {
	text := strings.TrimSpace(content)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	text = strings.TrimSpace(text)
	text, normalized := normalizeJSONStructure(text)
	var parsed consoleReplySchema
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return strings.TrimSpace(content), nil, normalized, fmt.Errorf("输出不是 JSON：%v", err)
	}
	if parsed.Reply == "" && len(parsed.Drafts) == 0 {
		return strings.TrimSpace(content), nil, normalized, fmt.Errorf("JSON 里没有 reply 与 drafts")
	}
	for _, d := range parsed.Drafts {
		if strings.TrimSpace(d.Title) == "" || len(d.Acceptance) == 0 || len(d.Sources) == 0 {
			return parsed.Reply, nil, normalized, fmt.Errorf("草案 %q 缺少验收标准或来源引用", d.Title)
		}
	}
	return parsed.Reply, parsed.Drafts, normalized, nil
}

// normalizeJSONStructure maps the two full-width punctuation marks a Chinese
// IME substitutes at JSON structural positions (U+FF0C comma, U+FF1A colon)
// back to ASCII. It tracks string literals and escapes, so a full-width comma
// inside a reply, title or acceptance item is never touched; an unmatched
// quote leaves the rest of the text looking like string content, which makes
// the function conservative rather than a repair for arbitrary corruption.
func normalizeJSONStructure(text string) (string, bool) {
	var b strings.Builder
	b.Grow(len(text))
	inString := false
	escaped := false
	changed := false
	for _, r := range text {
		if inString {
			switch {
			case escaped:
				escaped = false
			case r == '\\':
				escaped = true
			case r == '"':
				inString = false
			}
			b.WriteRune(r)
			continue
		}
		switch r {
		case '"':
			inString = true
			b.WriteRune(r)
		case '，':
			b.WriteByte(',')
			changed = true
		case '：':
			b.WriteByte(':')
			changed = true
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), changed
}

// consoleRoundPrompt assembles the round input: the three project documents
// verbatim (same source the commander uses), the ledger digest, the operator's
// cited intents with the facts they recorded, the operator message, and the
// attachment block.
func (s *Server) consoleRoundPrompt(text, attBlock string) string {
	var b strings.Builder
	b.WriteString(s.CommanderDocs())
	b.WriteString("## 账本摘要\n")
	b.WriteString(s.consoleLedgerDigest())
	if ids := citedIntentIDs(text, 8); len(ids) > 0 {
		b.WriteString("\n## 操作员引用的意图\n")
		var missing []string
		for _, id := range ids {
			in, ok := s.Store.GetIntent(id)
			if !ok {
				missing = append(missing, "@"+id)
				continue
			}
			desc := []rune(strings.TrimSpace(in.Description))
			if len(desc) > 1500 {
				desc = append(desc[:1500], []rune("…（截断）")...)
			}
			fmt.Fprintf(&b, "\n### @%s（%s）%s\n%s\n", in.ID, in.Status, in.Title, string(desc))
			// The facts a cited intent recorded are the citable part of "build
			// on that": they ride in full whether or not they are still among
			// the digest's newest.
			writeConsoleFacts(&b, s.Store.ListFacts(in.ID, 0), consoleCitedFacts)
		}
		if len(missing) > 0 {
			fmt.Fprintf(&b, "\n以下引用在账本中不存在：%s。不要把它们当作已核实的意图使用。\n", strings.Join(missing, "、"))
		}
	}
	b.WriteString("\n## 操作员消息\n")
	b.WriteString(text)
	if attBlock != "" {
		b.WriteString("\n" + attBlock)
	}
	return b.String()
}

// intentMentionRe matches the @in_xxx citation tokens the console composer
// inserts; inside a JSON string these stay plain text, so a regex over the
// operator message is enough.
var intentMentionRe = regexp.MustCompile(`@(in_[A-Za-z0-9]+)`)

// citedIntentIDs returns the cited intent ids in order of first appearance,
// deduplicated, at most max.
func citedIntentIDs(text string, max int) []string {
	seen := map[string]bool{}
	var ids []string
	for _, m := range intentMentionRe.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			ids = append(ids, m[1])
			if len(ids) >= max {
				break
			}
		}
	}
	return ids
}

// The ledger digest lists the newest rows of each kind; a larger ledger is
// counted, not listed.
const (
	consoleDigestIntents = 50
	consoleDigestFacts   = 100
	consoleCitedFacts    = 20
)

// consoleFactTitleRunes bounds one fact title in the digest.
const consoleFactTitleRunes = 120

// consoleLedgerDigest is a bounded view of the ledger, newest first: intents
// with status and stop reasons, then facts with kind, title and the intent
// that recorded them. It is a summary for orientation, never a substitute for
// the ledger itself — the assistant cites ids, the console resolves them from
// the real endpoints. Facts are listed because they are what a draft mounts:
// given intents alone, the assistant cited intent ids as fact sources.
func (s *Server) consoleLedgerDigest() string {
	var b strings.Builder
	intents := s.Store.ListIntents()
	b.WriteString("### 意图\n")
	for i, in := range intents {
		if i >= consoleDigestIntents {
			fmt.Fprintf(&b, "…（其余 %d 条意图略）\n", len(intents)-consoleDigestIntents)
			break
		}
		line := fmt.Sprintf("- %s（%s）%s", in.ID, in.Status, in.Title)
		if strings.HasSuffix(in.CreatedBy, "_assistant") {
			// The assistant's own track record: a suggestion the operator
			// confirmed and the commander then parked is the most direct
			// evidence of what not to propose again.
			line += "｜助手建议"
		}
		if in.ParkReason != "" {
			line += "｜停放：" + clipRunes(in.ParkReason, 160)
		} else if in.StoppedReason != "" {
			line += "｜上次停止：" + clipRunes(in.StoppedReason, 160)
		}
		b.WriteString(line + "\n")
	}
	if len(intents) == 0 {
		b.WriteString("（账本还没有意图）\n")
	}
	b.WriteString("### 事实\n")
	facts := s.Store.ListFacts("", 0)
	if len(facts) == 0 {
		b.WriteString("（账本还没有事实）\n")
	}
	writeConsoleFacts(&b, facts, consoleDigestFacts)
	return b.String()
}

// writeConsoleFacts lists facts newest first, at most max of them, and counts
// the rest.
func writeConsoleFacts(b *strings.Builder, facts []model.Fact, max int) {
	for i, f := range facts {
		if i >= max {
			fmt.Fprintf(b, "…（其余 %d 条事实略）\n", len(facts)-max)
			return
		}
		b.WriteString(consoleFactLine(f) + "\n")
	}
}

// consoleFactLine is one fact as the assistant may cite it. A withdrawn fact
// stays listed and marked: knowing an observation was retracted is judgment
// material, while mounting it is refused.
func consoleFactLine(f model.Fact) string {
	kind := f.Kind
	if f.Withdrawn() {
		kind += "，已撤回"
	}
	line := fmt.Sprintf("- %s（%s）%s", f.ID, kind, clipRunes(f.Title, consoleFactTitleRunes))
	if f.IntentID != "" {
		line += "｜来自 " + f.IntentID
	}
	return line
}

// consoleSystemPrompt is the assistant-mode contract: a staff officer, not a
// gate. It gives judgment with sources, says what it does not know, and never
// claims to have dispatched anything.
const consoleSystemPrompt = `你是项目现场的指挥官助手（助手模式）。你只做判断与建议：给判断、给出处、说不知道。
你读取的文档与账本摘要是判断材料；不要把摘要当成完整账本，引用时给出可以核对的 id。
你没有被授权执行任何动作：不能派发、不能改账本、不能调用工具。你产出的"意图建议"只是草案，操作员确认后就会派发（没空位或项目暂停时入队，恢复后自动派发）。
输出是严格 JSON，一个对象，无代码块外其他文本：
{"reply":"面向操作员的回复（自然语言）","drafts":[{"title":"一句话标题","goal":"这一步要做什么","acceptance":["怎样算完成，逐条"],"sources":[{"kind":"fact|evidence|doc|thread|intent","ref":"可核对的引用 id 或文档名"}]}]}
规则：
- 键序固定：先输出完整的 "reply"，再输出 "drafts"。回复是流式呈现给操作员的，reply 不先输出，操作员就一直看不到话。
- reply 必须有；drafts 可以为空数组。
- 每个 draft 必须有 acceptance 与 sources。draft 只放需要执行者实际去做的事：判断、裁决、核对账本这类你自己就能回答的，写进 reply，不提成 draft。
- draft 必须是你核实过的：目标是否已完成或已判 met、是否与已有意图重复、依据是否仍是当前口径（被 @ 引用的意图正文可能引用旧目标，账本摘要里的停放理由就是上一版建议被否的原因）。核实不了就把还需要核对什么写进 reply，不输出该 draft。
- kind=fact 的 ref 必须是账本摘要或引用意图里出现过的、未撤回的事实 id：它会挂载为该意图的前提，事实不存在的草案不会登记。引用意图用 kind=intent；不确定就标 thread 并说明依据。
- 不编造结论，不复述无法核对的细节。`
