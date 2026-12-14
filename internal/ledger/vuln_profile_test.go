package ledger

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// readProfileLines writes one handoff file plus the evidence files a line may
// cite, and returns what the file channel makes of it.
func readProfileLines(t *testing.T, body string, files map[string]string) Declared {
	t.Helper()
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), body)
	for name, content := range files {
		writeFile(t, filepath.Join(work, name), content)
	}
	decl, err := ReadDeclared(caseRoot, work)
	if err != nil {
		t.Fatal(err)
	}
	return decl
}

func warningsOf(decl Declared) string { return strings.Join(decl.Warnings, "\n") }

// A write-up whose shape the read side cannot render loses only the write-up —
// the rule an unusable grade follows — and the warning names the reason: a
// step without a title, and a step citing evidence that is not this fact's.
func TestInvalidWriteUpLosesOnlyTheProfileAndNamesWhy(t *testing.T) {
	decl := readProfileLines(t,
		`{"kind":"vuln","title":"无标题步骤","declaration_id":"d_1","summary":"s",`+
			`"profile":{"steps":[{"title":"","evidence":["raw/proof.txt"]}]}}`+"\n"+
			`{"kind":"vuln","title":"悬空引用","declaration_id":"d_2","summary":"s","evidence":["raw/proof.txt"],`+
			`"profile":{"steps":[{"title":"复现","evidence":["raw/proof.txt","raw/missing.txt"]}]}}`+"\n"+
			`{"kind":"vuln","title":"空白标题步骤","declaration_id":"d_3","summary":"s",`+
			`"profile":{"steps":[{"title":"   ","evidence":["raw/proof.txt"]}]}}`+"\n",
		map[string]string{"raw/proof.txt": "GET /admin 200"})
	if decl.Bad != 0 || len(decl.Facts) != 3 {
		t.Fatalf("bad = %d facts = %d warnings:\n%s", decl.Bad, len(decl.Facts), warningsOf(decl))
	}
	for _, df := range decl.Facts {
		if df.Profile != nil {
			t.Fatalf("「%s」kept a write-up the read side cannot render: %+v", df.Title, df.Profile)
		}
	}
	warnings := warningsOf(decl)
	for _, want := range []string{
		"事实「无标题步骤」的剖面已忽略：第 1 步没有标题",
		"事实「空白标题步骤」的剖面已忽略：第 1 步没有标题",
		`事实「悬空引用」的剖面已忽略：第 1 步的证据引用「raw/missing.txt」解析不到本条事实的证据`,
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warning missing %q in:\n%s", want, warnings)
		}
	}
}

// A well-shaped write-up lands whole: every slot, and the fact owns its own
// copy of every list (the parse layer's line is reused and must not be able to
// reach into the ledger through a shared slice).
func TestWellShapedWriteUpLandsWhole(t *testing.T) {
	decl := readProfileLines(t,
		`{"kind":"vuln","title":"越权读订单","declaration_id":"d_1","summary":"s","severity":"high",`+
			`"severity_note":"可读全部订单数据","evidence":["raw/proof.txt"],`+
			`"profile":{"vuln_type":"越权访问","cwe":"CWE-639","assets":["api.example.com"],"urls":["https://api.example.com/orders"],`+
			`"impact":"读出全部订单","steps":[{"title":"以普通用户请求订单列表","context":"登录普通用户","result":"200 与全量订单","evidence":["raw/proof.txt"]}],`+
			`"harms":["订单数据泄露"],"fixes":["按归属过滤订单"],"sample":"order ids","boundary":"未写回"}}`+"\n",
		map[string]string{"raw/proof.txt": "GET /orders 200"})
	if decl.Bad != 0 || len(decl.Facts) != 1 || warningsOf(decl) != "" {
		t.Fatalf("bad = %d facts = %d warnings:\n%s", decl.Bad, len(decl.Facts), warningsOf(decl))
	}
	df := decl.Facts[0]
	if df.SeverityNote != "可读全部订单数据" {
		t.Fatalf("rationale = %q", df.SeverityNote)
	}
	p := df.Profile
	if p == nil || p.VulnType != "越权访问" || p.CWE != "CWE-639" || p.Impact != "读出全部订单" ||
		p.Accounts != "" || p.Sample != "order ids" || p.Boundary != "未写回" ||
		strings.Join(p.Assets, ",") != "api.example.com" || strings.Join(p.URLs, ",") != "https://api.example.com/orders" ||
		strings.Join(p.Harms, ",") != "订单数据泄露" || strings.Join(p.Fixes, ",") != "按归属过滤订单" {
		t.Fatalf("write-up landed incomplete: %+v", p)
	}
	if len(p.Steps) != 1 || p.Steps[0].Title != "以普通用户请求订单列表" || p.Steps[0].Context != "登录普通用户" ||
		p.Steps[0].Result != "200 与全量订单" || p.Steps[0].Request != "" || strings.Join(p.Steps[0].Evidence, ",") != "raw/proof.txt" {
		t.Fatalf("step landed incomplete: %+v", p.Steps)
	}
}

// A settlement copies the write-up into the fact, and the stored row never
// shares list backing with the parsed line.
func TestStoredWriteUpDoesNotShareSlicesWithTheLine(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	applyRun(t, st, 0)
	line := DeclaredFact{
		DeclarationID: "d_1", Offset: 0, Location: ".zrcin/facts.jsonl#bytes=0-10",
		Kind: "vuln", Title: "同一观察", Summary: "s", Confidence: "observed", Proof: "dynamic",
		SeverityNote: "一句定级依据",
		Profile:      &model.VulnDetails{Assets: []string{"a.example"}, Steps: []model.VulnStep{{Title: "一步", Evidence: []string{"raw/a.txt"}}}},
	}
	res, err := ApplyDeclaration(st, "in_1", "run_1", line, nil)
	if err != nil || !res.Created {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	line.Profile.Assets[0] = "mutated"
	line.Profile.Steps[0].Evidence[0] = "mutated"
	stored, _ := st.FactByID(res.FactID)
	if stored.SeverityNote != "一句定级依据" || stored.Profile == nil ||
		stored.Profile.Assets[0] != "a.example" || stored.Profile.Steps[0].Evidence[0] != "raw/a.txt" {
		t.Fatalf("stored write-up shares backing with the parsed line: %+v", stored.Profile)
	}
}

// The write-up is part of the assertion: a changed step is a new claim version,
// which is what makes an old review stop covering it. The rationale rides with
// the grade instead — re-wording it keeps the version — and a later line that
// omits both keeps what the row already has.
func TestWriteUpIsPartOfTheClaimAndTheRationaleIsNot(t *testing.T) {
	st := openApplyLedger(t)
	applyRun(t, st, 0)
	line := applyLine("d_1", "s", 0)
	line.Severity, line.SeverityNote = model.SeverityHigh, "高：可读全量数据"
	line.Profile = &model.VulnDetails{Steps: []model.VulnStep{{Title: "一步"}}}
	first, err := ApplyDeclaration(st, "in_1", "run_1", line, nil)
	if err != nil {
		t.Fatal(err)
	}
	fact, _ := st.FactByID(first.FactID)
	if fact.ClaimVersion != 1 {
		t.Fatalf("version after the first declaration = %d", fact.ClaimVersion)
	}

	changed := line
	changed.Profile = &model.VulnDetails{Steps: []model.VulnStep{{Title: "一步"}, {Title: "两步"}}}
	if _, err := ApplyDeclaration(st, "in_1", "run_1", changed, nil); err != nil {
		t.Fatal(err)
	}
	fact, _ = st.FactByID(first.FactID)
	if fact.ClaimVersion != 2 || len(fact.Profile.Steps) != 2 {
		t.Fatalf("a changed write-up did not start a new claim: v%d %+v", fact.ClaimVersion, fact.Profile)
	}

	// The write-up is the one already on the row; only the wording of the
	// rationale changes.
	reworded := changed
	reworded.SeverityNote = "高：数据可被任意用户读出"
	if _, err := ApplyDeclaration(st, "in_1", "run_1", reworded, nil); err != nil {
		t.Fatal(err)
	}
	fact, _ = st.FactByID(first.FactID)
	if fact.ClaimVersion != 2 || fact.SeverityNote != "高：数据可被任意用户读出" {
		t.Fatalf("the rationale must ride with the grade, not the claim: v%d %q", fact.ClaimVersion, fact.SeverityNote)
	}
	if len(fact.Profile.Steps) != 2 {
		t.Fatalf("a line whose write-up differs only by content-less shape rewrote the stored one: %+v", fact.Profile)
	}

	omitted := applyLine("d_1", "s", 10)
	if _, err := ApplyDeclaration(st, "in_1", "run_1", omitted, nil); err != nil {
		t.Fatal(err)
	}
	fact, _ = st.FactByID(first.FactID)
	if fact.ClaimVersion != 2 || fact.SeverityNote == "" || len(fact.Profile.Steps) != 2 {
		t.Fatalf("omission cleared the write-up or the rationale: v%d %q %+v", fact.ClaimVersion, fact.SeverityNote, fact.Profile)
	}
}

// nil and empty lists are the same write-up: a duplicate read that parses an
// empty list where the row holds none must not look like a change.
func TestEmptyAndMissingListsAreTheSameWriteUp(t *testing.T) {
	none := &model.VulnDetails{Steps: []model.VulnStep{{Title: "一步"}}}
	empty := &model.VulnDetails{Assets: []string{}, URLs: []string{}, Harms: []string{}, Fixes: []string{},
		Steps: []model.VulnStep{{Title: "一步", Evidence: []string{}}}}
	if !sameProfile(none, empty) || sameProfile(none, nil) || !sameProfile(nil, nil) {
		t.Fatal("empty and missing lists must compare equal, and only nil equals nil")
	}
}

// The structured channel runs the same one rule: an invalid write-up is
// dropped and reported, a well-shaped one is kept.
func TestStructuredChannelRunsTheSameWriteUpRule(t *testing.T) {
	untitled := DeclaredFact{Kind: "vuln", Title: "无标题步骤", DeclarationID: "d_1",
		Profile: &model.VulnDetails{Steps: []model.VulnStep{{Evidence: []string{"raw/proof.txt"}}}}}
	warnings, err := NormalizeStructured(&untitled, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if untitled.Profile != nil || !strings.Contains(strings.Join(warnings, "\n"), "事实「无标题步骤」的剖面已忽略：第 1 步没有标题") {
		t.Fatalf("invalid write-up kept (%+v) or unreported (%v)", untitled.Profile, warnings)
	}

	shaped := DeclaredFact{Kind: "vuln", Title: "越权", DeclarationID: "d_2",
		Profile: &model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Title: "复现"}}}}
	if warnings, err := NormalizeStructured(&shaped, "", ""); err != nil || shaped.Profile == nil {
		t.Fatalf("well-shaped write-up rejected: %v (%v)", err, warnings)
	}
}

// An ingest that lands a profile-carrying line settles without counting the
// line as bad or warning about it.
func TestIngestSettlesAWriteUpLine(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"越权读订单","declaration_id":"d_1","summary":"s","severity":"high",`+
			`"profile":{"vuln_type":"越权访问","steps":[{"title":"复现"}]}}`+"\n")
	if n := g.OnFinish("run_1", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}
	facts := st.ListFacts("in_x", 0)
	if len(facts) != 1 || facts[0].Profile == nil || facts[0].Profile.VulnType != "越权访问" || facts[0].Severity != model.SeverityHigh {
		t.Fatalf("stored fact lost its write-up: %+v", facts)
	}
}
