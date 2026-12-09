package api

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func honeypotFixture(t *testing.T) (*Server, *project.Project, string, *payloads.HoneypotVerdict) {
	t.Helper()
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "蜜罐测试", Status: model.StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Purpose: ""})
	if err != nil {
		t.Fatal(err)
	}
	verdict := &payloads.HoneypotVerdict{
		Target: "10.0.0.5:2222", Tool: "gogo", Score: 0.95,
		Hits: []payloads.HoneypotHit{{
			ID: "cowrie_default_ssh_banner", Name: "Cowrie", Confidence: 0.95,
			Matches: []payloads.HoneypotMatch{{Field: "port", Pattern: "2222", Value: "2222"}},
		}},
	}
	return s, p, run.ID, verdict
}

// One note per target×signature, refreshed: the same signature scored again by
// another request or another run updates the one note instead of appending a
// row per exchange. No sidecar, no note.
func TestHoneypotHitLandsOneNotePerTargetAndSignature(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)

	s.noteHoneypotHit(runID, verdict)
	s.noteHoneypotHit(runID, verdict) // the same signature seen again (another request)
	notes := honeypotNotes(p)
	if len(notes) != 1 {
		t.Fatalf("notes = %d, want exactly one for the single hit", len(notes))
	}
	note := notes[0]
	if note.Title != "蜜罐命中：10.0.0.5:2222（Cowrie）" || note.Kind != "note" || note.EntityRef != "10.0.0.5:2222" {
		t.Fatalf("note = %+v", note)
	}
	if note.Origin != model.OriginDerived || !containsTag(note.Tags, "honeypot") {
		t.Fatalf("note provenance = %+v tags=%v", note.Origin, note.Tags)
	}
	if !containsAll(note.Summary, "Cowrie", "0.95") || !containsAll(note.Doc, "10.0.0.5:2222", "port", "2222") {
		t.Fatalf("note content = %q / %q", note.Summary, note.Doc)
	}

	// A second signature on the same target is its own note: a sidecar only
	// carries the signatures that matched on that exchange.
	second := &payloads.HoneypotVerdict{
		Target: "10.0.0.5:2222", Tool: "http", Score: 0.6,
		Hits: []payloads.HoneypotHit{{ID: "dione_ssh", Name: "Dione", Confidence: 0.6}},
	}
	s.noteHoneypotHit(runID, second)
	notes = honeypotNotes(p)
	if len(notes) != 2 {
		t.Fatalf("notes = %d, want one per signature", len(notes))
	}
	// A different target is a different note.
	other := *second
	other.Target = "10.0.0.9:8080"
	s.noteHoneypotHit(runID, &other)
	if len(honeypotNotes(p)) != 3 {
		t.Fatalf("the other target did not get its own note")
	}
}

// Without a sidecar nothing lands: the miss publishes nothing, on the ledger
// as anywhere else.
func TestHoneypotMissLandsNothing(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)
	s.noteHoneypotHit(runID, nil)
	s.noteHoneypotHit("run-that-does-not-exist", verdict)
	if notes := honeypotNotes(p); len(notes) != 0 {
		t.Fatalf("notes = %+v, want none", notes)
	}
}

// The project asset view joins the badge on the note's structured fields
// (shared with the mirror through pickHoneypotView): a service fact on the
// scored host:port carries the note, an unscored host does not.
func TestProjectAssetsCarryTheHoneypotBadge(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)
	// The api fixture has no hub around it, so the OnFact mirror does not
	// run; the test mirrors the two facts the way the hook would.
	svc := assetLibraryForTest(t)
	s.AssetLibrary = svc
	mirror := func(kind, title string) {
		svc.MirrorFact(p.ID, model.Fact{ID: "f-" + title, Kind: kind, Title: title, ClaimVersion: 1}, nil)
	}
	if _, err := p.Store.AddFact(model.Fact{IntentID: "in_other", Kind: "service", Title: "10.0.0.5:2222", Summary: "ssh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model.Fact{IntentID: "in_other", Kind: "host", Title: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}
	mirror("service", "10.0.0.5:2222")
	mirror("host", "10.0.0.9")
	s.noteHoneypotHit(runID, verdict)

	w := call(t, s, "GET", "/api/assets/members", nil)
	var body struct {
		Groups []struct {
			Asset struct {
				Label    string `json:"label"`
				Honeypot *struct {
					Target string `json:"target"`
				} `json:"honeypot"`
			} `json:"asset"`
			Children []struct {
				Label    string `json:"label"`
				Honeypot *struct {
					Target string `json:"target"`
				} `json:"honeypot"`
			} `json:"children"`
		} `json:"groups"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	// The service hangs under its IP root; the badge joins on both rows.
	find := func(label string) *struct {
		Label    string `json:"label"`
		Honeypot *struct {
			Target string `json:"target"`
		} `json:"honeypot"`
	} {
		for _, g := range body.Groups {
			if g.Asset.Label == label {
				return &g.Asset
			}
			for i := range g.Children {
				if g.Children[i].Label == label {
					return &g.Children[i]
				}
			}
		}
		return nil
	}
	svcRow := find("10.0.0.5:2222")
	if svcRow == nil {
		t.Fatalf("scored service missing from the membership view: %+v", body.Groups)
	}
	if svcRow.Honeypot == nil || svcRow.Honeypot.Target != "10.0.0.5:2222" {
		t.Fatalf("service badge = %+v", svcRow.Honeypot)
	}
	if unscored := find("10.0.0.9"); unscored != nil && unscored.Honeypot != nil {
		t.Fatalf("an unscored host grew a badge: %+v", unscored.Honeypot)
	}
}

func honeypotNotes(p *project.Project) []model.Fact {
	var out []model.Fact
	for _, f := range p.Store.ListFacts("", 0) {
		if f.Kind == "note" {
			out = append(out, f)
		}
	}
	return out
}

func containsTag(tags []string, want string) bool {
	for _, tag := range tags {
		if tag == want {
			return true
		}
	}
	return false
}

func containsAll(s string, wants ...string) bool {
	for _, want := range wants {
		if !strings.Contains(s, want) {
			return false
		}
	}
	return true
}

// 资产页的蜜罐标记按结构化的主机与端口连接：扫描产物那一路的 EntityRef
// 是 ip:port，捕获流量那一路是完整 URL（http://host:port/path）——两种都
// 要解析出 host:port 与 host 两个键；无端口的 URL 取 scheme 默认端口。
// 缺陷现场：URL 形式的键按最后一个冒号切分，host 变成 "http://127.0.0.1"，
// 执行者发出的 HTTP 请求产生的命中永远挂不到资产页。
func TestHoneypotBadgeKeysAcceptURLTargets(t *testing.T) {
	s, p := newBindingServer(t)
	addHit := func(entityRef string) {
		if _, err := p.Store.AddFact(model.Fact{
			IntentID: "in_x", Kind: "note", Title: "蜜罐命中：" + entityRef + "（X）",
			Summary: "命中", DeclaredConfidence: "observed", Origin: model.OriginDerived,
			EntityRef: entityRef, Tags: []string{"honeypot"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	addHit("10.0.0.5:8080")                   // 扫描产物：ip:port
	addHit("http://127.0.0.1:18080/tw-honey") // 捕获流量：完整 URL
	addHit("http://10.0.0.5/")                // 无端口：scheme 默认 80

	byTarget, byHost := s.honeypotHits()
	for _, want := range []string{"10.0.0.5:8080", "127.0.0.1:18080", "10.0.0.5:80"} {
		if _, ok := byTarget[want]; !ok {
			t.Fatalf("byTarget 缺少 %q：有 %v", want, keys(byTarget))
		}
	}
	for _, want := range []string{"10.0.0.5", "127.0.0.1"} {
		if _, ok := byHost[want]; !ok {
			t.Fatalf("byHost 缺少 %q：有 %v", want, keys(byHost))
		}
	}

	// 缺陷现场端到端：service 事实 127.0.0.1:18080 的行带蜜罐标记。
	if _, err := p.Store.AddFact(model.Fact{IntentID: "in_x", Kind: "service", Title: "127.0.0.1:18080", Summary: "http"}); err != nil {
		t.Fatal(err)
	}
	svc := assetLibraryForTest(t)
	s.AssetLibrary = svc
	svc.MirrorFact(p.ID, model.Fact{ID: "f-127.0.0.1:18080", Kind: "service", Title: "127.0.0.1:18080", ClaimVersion: 1}, nil)
	w := call(t, s, "GET", "/api/assets/members", nil)
	var body struct {
		Groups []struct {
			Asset struct {
				Label    string `json:"label"`
				Honeypot *struct {
					Target string `json:"target"`
				} `json:"honeypot"`
			} `json:"asset"`
			Children []struct {
				Label    string `json:"label"`
				Honeypot *struct {
					Target string `json:"target"`
				} `json:"honeypot"`
			} `json:"children"`
		} `json:"groups"`
	}
	if err := json.NewDecoder(w.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	badged := false
	for _, g := range body.Groups {
		for _, child := range g.Children {
			if child.Label == "127.0.0.1:18080" && child.Honeypot != nil &&
				child.Honeypot.Target == "http://127.0.0.1:18080/tw-honey" {
				badged = true
			}
		}
	}
	if !badged {
		t.Fatalf("service 行没有挂上 URL 形式的蜜罐标记：%s", w.Body.String())
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
