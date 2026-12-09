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
}

type seedReview struct {
	Fact    int    `json:"fact"`
	Verdict string `json:"verdict"`
	Notes   string `json:"notes"`
}

// buildSeed maps the material one-to-one: each evidence file, each fact (the
// fact's index references its evidence files in material order), each review
// bound to its fact index. The shell side validates and lands the payload
// through the import chain.
func buildSeed(sampleID string, material eval.ModelMaterial) seedPayload {
	p := seedPayload{SampleID: sampleID}
	for _, ev := range material.Evidence {
		p.Evidence = append(p.Evidence, seedEvidence{Name: ev.File, Content: ev.Content})
	}
	factIndex := map[string]int{}
	for i, f := range material.Facts {
		factIndex[f.ID] = i
		p.Facts = append(p.Facts, seedFact{
			Title:   f.Title,
			Summary: f.Conclusion,
			Doc:     strings.Join(f.Conditions, "\n"),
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

// loadPolicy reads the optional policy override, or falls back to the builtin
// whole-project policy. The summary travels into the run record so a
// comparison can refuse two runs judged under different rules.
func loadPolicy(path string) (eval.Policy, string, error) {
	if strings.TrimSpace(path) == "" {
		return eval.Policy{
			RequiredSections: defaultPolicyRequired(),
			PerFindingLines:  40,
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
