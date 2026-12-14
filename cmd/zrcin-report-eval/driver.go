package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zreport/eval"
)

// driver runs the whole loop against one instance: per sample — create a
// temporary project, feed the model-visible material, seed through the import
// chain, reconcile the ledger, trigger a real report generation, wait, fetch,
// evaluate, delete. A case that fails is recorded as a limitation of that
// case; the run record itself survives.
type driver struct {
	baseURL string
	token   string
	timeout time.Duration
}

func (d *driver) client() *client {
	return newClient(d.baseURL, d.token, d.timeout)
}

// runAll executes every sample in order and writes the run record plus the
// per-case review templates. An error naming the whole run (project create,
// record write) aborts everything; a per-case failure only marks that case.
func (d *driver) runAll(label string, ids []string, outDir string, policy eval.Policy, summary string, keep bool) (eval.Run, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return eval.Run{}, fmt.Errorf("创建输出目录 %s 失败：%v", outDir, err)
	}
	c := d.client()
	rec := eval.Run{
		Label:         label,
		PolicySummary: summary,
		Cases:         map[string]eval.CaseRecord{},
	}

	// 模型故障（provider_fault）或窗口关闭（run_window）暂停项目后，剩余
	// 每例都会走同一条失败链：停发剩余例，逐例记 Failure、无产出来源——
	// run 照常打印「失败 N 例」并以非零退出，记录仍写出，compare 把它们
	// 列为「未产出报告」（eval-S3）。
	stoppedByPause := false
	pauseKind := ""
	for _, id := range ids {
		if stoppedByPause {
			digest, derr := evalSampleDigest(id)
			if derr != nil {
				return rec, fmt.Errorf("样本 %s 摘要计算失败：%v", id, derr)
			}
			rec.Cases[id] = eval.CaseRecord{
				SampleDigest: digest,
				Failure:      fmt.Sprintf("项目已暂停（%s），未执行", pauseKind),
			}
			continue
		}
		sample, err := evalLoad(id)
		if err != nil {
			return eval.Run{}, fmt.Errorf("样本 %s 加载失败：%v", id, err)
		}
		digest, err := evalSampleDigest(id)
		if err != nil {
			return eval.Run{}, err
		}
		// Source is declared by runOne once a report exists (runOne also
		// records the failure otherwise). Pre-declaring it here made a failed
		// generation read as model output: cmdRun counted "0 failed" and
		// exited 0 on a run where a case never produced a report.
		caseRec := eval.CaseRecord{SampleDigest: digest}
		projectID, projectErr := d.runOne(c, sample, outDir, policy, &caseRec)
		rec.Cases[id] = caseRec
		if projectErr != nil {
			fmt.Fprintf(os.Stderr, "[warn] 样本 %s 失败：%v\n", id, projectErr)
			// 一例失败后先看项目状态：模型故障/窗口关闭就停发剩余例。板
			// 上状态就是项目接口面已有的来源；查询失败按例继续（与基线
			// 相同），不静默扩大停发。
			if st, perr := c.projectPauseState(); perr == nil && st.Paused && evalPauseStopsRun(st.Kind) {
				stoppedByPause = true
				pauseKind = st.Kind
			}
		}
		if projectID != "" && !keep {
			if err := c.deleteProject(projectID); err != nil {
				fmt.Fprintf(os.Stderr, "[warn] 临时项目 %s 删除失败，请人工清理：%v\n", projectID, err)
			}
		}
	}

	// The run-level model is the observed one only when every produced report
	// names the same model; otherwise it stays empty and the compare gate
	// names the drifting cases. 读取列表首行的做法读不到 purpose run 的模型
	// ——按例取回后才聚合成 run 级单值（S4 乙-2 的裁决）。
	rec.Model = consistentModel(rec)

	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return eval.Run{}, err
	}
	if err := os.WriteFile(filepath.Join(outDir, "run.json"), raw, 0o644); err != nil {
		return eval.Run{}, fmt.Errorf("写入 run.json 失败：%v", err)
	}
	// The review template: an empty four-axis review the human fills in
	// before compare can call the comparison complete. A file the human (or a
	// previous run) already wrote is preserved verbatim — a rerun of the same
	// -out must not wipe half-filled reviews (S4 乙-3).
	dir := filepath.Join(outDir, "reviews")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return eval.Run{}, err
	}
	preserved := 0
	for id := range rec.Cases {
		template, err := json.MarshalIndent(map[string]any{
			"reviewer": "",
			"scores":   map[string]int{},
		}, "", "  ")
		if err != nil {
			return eval.Run{}, err
		}
		path := filepath.Join(dir, id+".json")
		if _, err := os.Stat(path); err == nil {
			preserved++
			continue
		}
		if err := os.WriteFile(path, template, 0o644); err != nil {
			return eval.Run{}, fmt.Errorf("写入审阅模板失败：%v", err)
		}
	}
	if preserved > 0 {
		fmt.Fprintf(os.Stderr, "保留了 %d 份已有审阅（报告已重跑，请复核）\n", preserved)
	}
	return rec, nil
}

// runOne drives one sample end to end and fills the case record. It returns
// the project id (for deletion) even on failure, so the cleanup still runs.
// The record carries the failure: no report means no declared source, and
// the reason goes into Failure — cmdRun's failure count and compare both
// read it.
func (d *driver) runOne(c *client, sample eval.Sample, outDir string, policy eval.Policy, rec *eval.CaseRecord) (string, error) {
	projectID, err := d.runCase(c, sample, outDir, policy, rec)
	if err != nil {
		rec.Source = ""
		rec.Failure = err.Error()
	}
	return projectID, err
}

func (d *driver) runCase(c *client, sample eval.Sample, outDir string, policy eval.Policy, rec *eval.CaseRecord) (string, error) {
	stamp := time.Now().UTC().Format("20060102-150405")
	projectID, err := c.createProject(
		fmt.Sprintf("report-eval-%s-%s", sample.ID, stamp),
		sample.Project.Start,
		sample.Project.End,
		sample.Project.Start,
	)
	if err != nil {
		return "", fmt.Errorf("临时项目创建失败：%v", err)
	}
	if err := c.saveConstraints(joinConstraints(sample)); err != nil {
		return projectID, fmt.Errorf("约束文档写入失败：%v", err)
	}
	material := sample.ModelMaterial()
	seeded, err := c.seedMaterial(buildSeed(sample.ID, material))
	if err != nil {
		if evalNotMounted(err) {
			return projectID, fmt.Errorf("实例没有以评测模式启动：启动实例时加 --report-eval（且指向临时数据目录的隔离实例），已停止，未触发任何生成：%v", err)
		}
		return projectID, fmt.Errorf("样本灌入失败：%v", err)
	}
	if err := c.reconcileFacts(seeded, len(material.Facts)); err != nil {
		return projectID, fmt.Errorf("事实对账失败：%v", err)
	}
	runID, err := c.startReport()
	if err != nil {
		if evalNotMounted(err) {
			return projectID, fmt.Errorf("实例没有以评测模式启动：启动实例时加 --report-eval，已停止，未触发任何生成：%v", err)
		}
		return projectID, fmt.Errorf("报告生成触发失败：%v", err)
	}
	reportID, err := c.waitForReport(runID, d.timeout)
	if err != nil {
		return projectID, fmt.Errorf("报告生成未完成：%v", err)
	}
	// The run row carries the model the report generation observed (written at
	// settlement, report.go recordRun). A row that is gone or carries no model
	// records empty — the compare gate names the case instead of pretending.
	if row, rerr := c.runRow(runID); rerr == nil {
		rec.Model = row.Model
	}
	index, err := c.reportFile(reportID, "index.md")
	if err != nil {
		return projectID, fmt.Errorf("index.md 取回失败：%v", err)
	}
	findings, err := c.reportFile(reportID, "findings.json")
	if err != nil {
		return projectID, fmt.Errorf("findings.json 取回失败：%v", err)
	}
	snapshot, err := c.reportFile(reportID, "snapshot.json")
	if err != nil {
		return projectID, fmt.Errorf("snapshot.json 取回失败：%v", err)
	}

	dir := filepath.Join(outDir, sample.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return projectID, fmt.Errorf("样本目录创建失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.md"), index, 0o644); err != nil {
		return projectID, err
	}
	if err := os.WriteFile(filepath.Join(dir, "findings.json"), findings, 0o644); err != nil {
		return projectID, err
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapshot, 0o644); err != nil {
		return projectID, err
	}

	rep, err := eval.ParseReport(dir)
	if err != nil {
		return projectID, fmt.Errorf("报告解析失败：%v", err)
	}
	rec.Metrics = eval.Evaluate(rep, sample, policy)
	rec.OutputIndexSHA256 = sha256Hex(index)
	rec.OutputFindingsSHA256 = sha256Hex(findings)
	rec.Source = eval.SourceModel
	return projectID, nil
}

func joinConstraints(sample eval.Sample) string {
	lines := make([]string, 0, len(sample.Project.Constraints))
	for _, c := range sample.Project.Constraints {
		lines = append(lines, "- "+c)
	}
	return "报告评测项目的内置约束（离线合成材料）：\n" + strings.Join(lines, "\n")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// consistentModel collapses the per-case observed models into the run-level
// value: one distinct non-empty model when every produced report names the
// same one, empty otherwise. The empty run-level value never hides a drift —
// compare judges the per-case models and names the cases that differ.
func consistentModel(rec eval.Run) string {
	model := ""
	for _, c := range rec.Cases {
		if c.Source != eval.SourceModel {
			continue
		}
		if model == "" {
			model = c.Model
		} else if c.Model != model {
			return ""
		}
	}
	return model
}
