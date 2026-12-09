package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/c1ayooo/4zreport/eval"
)

// evalIDs / evalLoad / evalSampleDigest are thin aliases over the eval
// package: the command's only view of the corpus.
func evalIDs() []string { return eval.IDs() }

func evalLoad(id string) (eval.Sample, error) { return eval.Load(id) }

func evalSampleDigest(id string) (string, error) { return eval.SampleDigest(id) }

func defaultRunTimeout() time.Duration { return 10 * time.Minute }

func knownSample(id string) bool {
	for _, candidate := range evalIDs() {
		if candidate == id {
			return true
		}
	}
	return false
}

// feed is the isolation boundary: it converts the sample's model-visible
// material into the seed payload. It takes eval.ModelMaterial — not Sample —
// so the reviewer guide and the reference digest cannot reach the instance
// through this function even by mistake.
type seedPayload struct {
	SampleID string         `json:"sample_id"`
	Evidence []seedEvidence `json:"evidence"`
	Facts    []seedFact     `json:"facts"`
	Reviews  []seedReview   `json:"reviews"`
}

type seedEvidence struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type seedFact struct {
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Doc      string `json:"doc,omitempty"`
	Evidence []int  `json:"evidence"`
	// Severity/SeverityNote/Profile 随样本事实原样进种子：报告侧的逐字槽位
	// 来自它们。剖面键与外壳账本的 VulnDetails 一致，直传不再造第二套键名。
	Severity     string           `json:"severity,omitempty"`
	SeverityNote string           `json:"severity_note,omitempty"`
	Profile      eval.VulnProfile `json:"profile"`
}

type seedReview struct {
	Fact    int    `json:"fact"`
	Verdict string `json:"verdict"`
	Notes   string `json:"notes"`
}

// buildSeed maps the material one-to-one: each evidence file, each fact (the
// fact's evidence indexes derive from its profile steps' citations — the
// corpus guarantees every citation resolves to a sample file, so the seeded
// fact carries its whole proof set), each review bound to its fact index.
// The shell side validates and lands the payload through the import chain.
func buildSeed(sampleID string, material eval.ModelMaterial) seedPayload {
	p := seedPayload{SampleID: sampleID}
	fileIndex := make(map[string]int, len(material.Evidence))
	for i, ev := range material.Evidence {
		p.Evidence = append(p.Evidence, seedEvidence{Name: ev.File, Content: ev.Content})
		fileIndex[ev.File] = i
	}
	factIndex := map[string]int{}
	for i, f := range material.Facts {
		factIndex[f.ID] = i
		var evIndexes []int
		for _, step := range f.Profile.Steps {
			for _, cite := range step.Evidence {
				if idx, ok := fileIndex[cite]; ok && !containsInt(evIndexes, idx) {
					evIndexes = append(evIndexes, idx)
				}
			}
		}
		p.Facts = append(p.Facts, seedFact{
			Title:        f.Title,
			Summary:      f.Conclusion,
			Doc:          strings.Join(f.Conditions, "\n"),
			Evidence:     evIndexes,
			Severity:     f.Severity,
			SeverityNote: f.SeverityNote,
			Profile:      f.Profile,
		})
	}
	// reviews reference facts by id in the corpus; the payload wants indexes
	// into the fact list just built.
	for _, r := range material.Reviews {
		idx, ok := factIndex[r.Fact]
		if !ok {
			continue // a review without its fact cannot be seeded; the shell's
			// fact-for-fact reconciliation catches the mismatch anyway
		}
		p.Reviews = append(p.Reviews, seedReview{Fact: idx, Verdict: r.Verdict, Notes: r.Notes})
	}
	return p
}

func containsInt(values []int, v int) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

// loadPolicy reads the optional policy override, or falls back to the builtin
// whole-project policy. The summary travels into the run record so a
// comparison can refuse two runs judged under different rules.
func loadPolicy(path string) (eval.Policy, string, error) {
	if strings.TrimSpace(path) == "" {
		return eval.Policy{
			RequiredSections: defaultPolicyRequired(),
			PerFindingLines:  defaultPolicyLines,
		}, defaultPolicySummary(), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return eval.Policy{}, "", fmt.Errorf("读取 -policy-file 失败：%v", err)
	}
	var policy eval.Policy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return eval.Policy{}, "", fmt.Errorf("-policy-file 不是合法的 eval.Policy JSON：%v", err)
	}
	if len(policy.RequiredSections) == 0 || policy.PerFindingLines <= 0 {
		return eval.Policy{}, "", fmt.Errorf("-policy-file 的 RequiredSections 与 PerFindingLines 都必须给出（后者为正）")
	}
	return policy, fmt.Sprintf("自定义规则（-policy-file）：每条漏洞不超过 %d 行，必含项 %s",
		policy.PerFindingLines, strings.Join(policy.RequiredSections, "、")), nil
}
