package api

// 4z fork-owned. The operator-only endpoints of the report-eval command
// (cmd/zrcin-report-eval, docs/report-eval.md). They are mounted only when
// the instance runs in evaluation mode (ProductState.EvalMode, the --report-eval
// startup flag): a real instance without the flag answers 404, so a mistyped
// ZRCIN_EVAL_BASE_URL cannot seed synthetic facts, spend model budget or
// publish anything anywhere.
//
// The seed endpoint lands a sample's model-visible material into this
// project's ledger, following the import chain — a synthetic done intent per
// sample, each evidence file preserved and attached, each fact written with
// Origin=derived (these are synthesized corpus facts, not executor
// declarations — the origin says so verbatim), each review copied verbatim
// from the sample. The review-guide material never reaches this endpoint:
// the caller feeds eval.ModelMaterial and nothing else, and this handler
// reads no sample data of its own.
//
// Validation is whole-payload before anything lands: a rejected seed leaves
// no intent, no evidence and no facts behind. Once the writes begin, a
// failure (I/O, store) answers 500 naming the step; the synthetic intent
// stays in the project and the caller's temporary-project delete is the
// cleanup — this endpoint does not try to roll back a half-written sample.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/ledger"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// SetEvalMode arms the instance's evaluation mode. The hub calls it from the
// --report-eval startup flag before any project mux is built: the flag
// decides whether the two eval routes exist at all.
func (s *Server) SetEvalMode(on bool) {
	s.ProductState().EvalMode = on
}

// evalModeOn reports whether the instance started with --report-eval.
func (s *Server) evalModeOn() bool {
	return s.Product != nil && s.Product.EvalMode
}

// evalOperatorOnly is the one gate for both eval endpoints, the same rule the
// operator-scope surfaces apply: a resolved participant identity or a harness
// session means a model is calling, and a commander actor claim means the
// session wrote through the project credential. Both are absent for a real
// console operator request.
func evalOperatorOnly(w http.ResponseWriter, r *http.Request) bool {
	if _, participant := identityOf(r); participant || harnessSession(r) || actorOf(r) != collab.OperatorID {
		http.NotFound(w, r)
		return false
	}
	return true
}

// evalSeedRequest is the seed payload the command assembles from
// eval.ModelMaterial. Evidence contents are UTF-8 text; fact and review
// entries reference evidence by slice index. 事实还可带十段剖面（profile）
// 与等级两槽（severity / severity_note）：合成样本与真实声明同一形状，
// 报告侧才有逐字槽位可转写。
type evalSeedRequest struct {
	SampleID string `json:"sample_id"`
	Evidence []struct {
		Name    string `json:"name"`
		Content string `json:"content"`
	} `json:"evidence"`
	Facts []struct {
		Title    string `json:"title"`
		Summary  string `json:"summary"`
		Doc      string `json:"doc,omitempty"`
		Evidence []int  `json:"evidence"`
		// Severity 是等级原值（critical|high|medium|low，空 = 未标注）；
		// SeverityNote 是一句定级依据；Profile 是漏洞的十段剖面。三者按
		// 原样落账，剖面形状与声明通道同一套结构校验。
		Severity     string             `json:"severity,omitempty"`
		SeverityNote string             `json:"severity_note,omitempty"`
		Profile      *model.VulnDetails `json:"profile,omitempty"`
	} `json:"facts"`
	Reviews []struct {
		Fact    int    `json:"fact"`
		Verdict string `json:"verdict"`
		Notes   string `json:"notes"`
	} `json:"reviews"`
}

func (s *Server) evalSeed(w http.ResponseWriter, r *http.Request) {
	if !evalOperatorOnly(w, r) {
		return
	}
	var req evalSeedRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求体不是合法 JSON："+err.Error())
		return
	}
	if req.SampleID == "" {
		writeErr(w, 400, "sample_id 为空：评测灌入要标明样本")
		return
	}
	// Everything validates before anything lands: a rejected seed must leave
	// no intent, no evidence and no facts behind, or a retried run would
	// double-seed the same sample.
	for i, ev := range req.Evidence {
		// 文件部分是 "/"、"." 或空时 WriteFile 必败：预检按第几条证据
		// 点名回 400，整包不落账（S4 乙-1 的配套预检）。
		if base := filepath.Base(ev.Name); base == "/" || base == "." || base == "" {
			writeErr(w, 400, fmt.Sprintf("evidence[%d] 的 name %q 没有可写的文件名", i, ev.Name))
			return
		}
		if ev.Name == "" || ev.Content == "" {
			writeErr(w, 400, fmt.Sprintf("evidence[%d] 的 name 或 content 为空", i))
			return
		}
	}
	for i, f := range req.Facts {
		if f.Title == "" || f.Summary == "" {
			writeErr(w, 400, fmt.Sprintf("facts[%d] 的 title 或 summary 为空", i))
			return
		}
		for _, idx := range f.Evidence {
			if idx < 0 || idx >= len(req.Evidence) {
				writeErr(w, 400, fmt.Sprintf("facts[%d] 引用了不存在的证据下标 %d", i, idx))
				return
			}
		}
		// 剖面形状与声明通道同一套结构校验（ledger.VulnProfileReason）：
		// 步骤有标题、步骤的证据引用能解析到本条事实的证据（语料的引用按
		// 证据原文件名走）。只查结构，不做内容判断；不合法整包拒绝，什么
		// 都不落。
		if f.Profile != nil {
			names := make(map[string]bool, len(f.Evidence))
			for _, idx := range f.Evidence {
				names[filepath.Base(req.Evidence[idx].Name)] = true
			}
			if reason := ledger.VulnProfileReason(f.Profile, names); reason != "" {
				writeErr(w, 400, fmt.Sprintf("facts[%d] 的 profile %s", i, reason))
				return
			}
		}
	}
	for i, rev := range req.Reviews {
		if rev.Fact < 0 || rev.Fact >= len(req.Facts) {
			writeErr(w, 400, fmt.Sprintf("reviews[%d] 引用了不存在的事实下标 %d", i, rev.Fact))
			return
		}
		switch rev.Verdict {
		case "pass", "reject", "needs_evidence":
		default:
			writeErr(w, 400, fmt.Sprintf("reviews[%d] 的 verdict %q 不认识（pass/reject/needs_evidence）", i, rev.Verdict))
			return
		}
		if strings.TrimSpace(rev.Notes) == "" {
			writeErr(w, 400, fmt.Sprintf("reviews[%d] 缺少理由：人工判定必须写理由", i))
			return
		}
	}

	// One synthetic done intent per sample, the way ledger.AttachImport creates
	// one per imported file: the intent carries nothing live and exists so the
	// facts and evidence have a home.
	in, err := s.Store.CreateIntent(model.Intent{
		Title:       "报告评测样本 " + req.SampleID,
		Description: "报告评测的离线合成材料，不对应真实目标；由 zrcin-report-eval 经灌入接口写入。",
	})
	if err != nil {
		writeErr(w, 500, "合成意图创建失败："+err.Error())
		return
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		writeErr(w, 500, "合成意图收口失败："+err.Error())
		return
	}

	// Evidence files land under the case root and go through the same
	// preservation the import chain uses: the ledger's address is the
	// preserved object, not the working copy (F2/D150).
	evIDs := make([]string, len(req.Evidence))
	// The directory is constant across the loop: create it once.
	dir := filepath.Join(s.CaseRoot, in.ID, "eval")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "证据目录创建失败："+err.Error())
		return
	}
	for i, ev := range req.Evidence {
		// The working copy is prefixed with the evidence index: two sample
		// entries named a/report.txt and b/report.txt cannot collapse onto one
		// file, so a same-name pair can no longer overwrite each other's copy
		// (S4 乙-1 的结构性修法)。
		dst := filepath.Join(dir, fmt.Sprintf("%03d-%s", i, filepath.Base(ev.Name)))
		if err := os.WriteFile(dst, []byte(ev.Content), 0o644); err != nil {
			writeErr(w, 500, "证据文件写入失败："+err.Error())
			return
		}
		preserved, err := evidence.Preserve(s.CaseRoot, dst)
		if err != nil {
			writeErr(w, 500, fmt.Sprintf("evidence[%d] 保全失败：%v", i, err))
			return
		}
		row, err := s.Store.AddEvidence(model.Evidence{
			IntentID:  in.ID,
			Name:      filepath.Base(ev.Name),
			Mime:      "text/plain",
			Size:      preserved.Size,
			URI:       preserved.URI,
			Digest:    preserved.Digest,
			SourceURI: evidence.OriginPath(s.CaseRoot, dst),
			CreatedAt: time.Now(),
		})
		if err != nil {
			writeErr(w, 500, fmt.Sprintf("evidence[%d] 入账失败：%v", i, err))
			return
		}
		evIDs[i] = row.ID
	}

	factIDs := make([]string, len(req.Facts))
	factVersions := make([]uint64, len(req.Facts))
	for i, f := range req.Facts {
		if f.Title == "" || f.Summary == "" {
			writeErr(w, 400, fmt.Sprintf("facts[%d] 的 title 或 summary 为空", i))
			return
		}
		evRefs := make([]string, 0, len(f.Evidence))
		for _, idx := range f.Evidence {
			evRefs = append(evRefs, evIDs[idx])
		}
		row, err := s.Store.AddFact(model.Fact{
			IntentID:           in.ID,
			Kind:               "vuln",
			Title:              f.Title,
			Summary:            f.Summary,
			Doc:                f.Doc,
			DeclaredConfidence: "observed",
			Origin:             model.OriginDerived,
			EvidenceIDs:        evRefs,
			Severity:           f.Severity,
			SeverityNote:       f.SeverityNote,
			Profile:            f.Profile,
		})
		if err != nil {
			writeErr(w, 500, fmt.Sprintf("facts[%d] 入账失败：%v", i, err))
			return
		}
		factIDs[i] = row.ID
		factVersions[i] = row.ClaimVersion
	}

	// The sample's review records copy verbatim, through the same store call
	// the operator's review page uses — so a seeded fact is judged exactly the
	// way a real one is.
	type seededFact struct {
		Index        int    `json:"index"`
		ID           string `json:"id"`
		Title        string `json:"title"`
		ClaimVersion uint64 `json:"claim_version"`
	}
	out := struct {
		SampleID string       `json:"sample_id"`
		IntentID string       `json:"intent_id"`
		Evidence []string     `json:"evidence"`
		Facts    []seededFact `json:"facts"`
	}{SampleID: req.SampleID, IntentID: in.ID, Evidence: evIDs, Facts: []seededFact{}}
	for i, rev := range req.Reviews {
		if _, err := s.Store.ReviewFact(model.Review{
			FactID: factIDs[rev.Fact], Verdict: rev.Verdict, Notes: rev.Notes,
			ClaimVersion: factVersions[rev.Fact],
		}); err != nil {
			if errors.Is(err, store.ErrReviewConflict) {
				writeErr(w, http.StatusConflict, err.Error())
				return
			}
			writeErr(w, 500, fmt.Sprintf("reviews[%d] 入账失败：%v", i, err))
			return
		}
	}
	for i, id := range factIDs {
		out.Facts = append(out.Facts, seededFact{Index: i, ID: id, Title: req.Facts[i].Title, ClaimVersion: factVersions[i]})
	}
	writeJSON(w, http.StatusOK, out)
}

// evalReport is the evaluation-mode report trigger: the same receipt as
// createReport (202 queued with the run id, 409 busy, 503 no harness), but
// the generator runs through StartEvalReport — the pause-safe channel and a
// never-publishing trigger, so the synthetic reports cannot reach the IM
// channels a real instance may have configured. The run covers the whole
// engagement (fact ID empty), the same scope the manual trigger uses.
func (s *Server) evalReport(w http.ResponseWriter, r *http.Request) {
	if !evalOperatorOnly(w, r) {
		return
	}
	// 暂停闸（eval-S3）：项目停在模型故障（provider_fault）时，再触发的报告
	// 只会走同一条故障链；运行窗口关闭同理。两个种类取 projectState 的常量。
	// 其他暂停——操作员暂停、待命——不拦：评测实例是一次性的，但发起口与
	// 别的口的规则一致。409 点名暂停种类。
	if st := s.projectState(); st.Paused && (st.Kind == pauseKindProviderFault || st.Kind == pauseKindRunWindow) {
		writeErr(w, http.StatusConflict, fmt.Sprintf(
			"项目已暂停（%s）：模型故障或窗口未恢复前，每次触发报告都会走同一条故障链", st.Kind))
		return
	}
	if s.Reports == nil {
		writeErr(w, 503, "报告未启用（未找到 harness）")
		return
	}
	runID, err := s.Reports.StartEvalReport(s.Ctx, "", func(err error) { log.Printf("report-eval: %v", err) })
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "run_id": runID})
}
