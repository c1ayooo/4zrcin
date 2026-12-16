package assetsmirror

// The identity graph through the shell's mirror: the live fact path double-
// writes (project store with evidence, graph with identity only), withdrawals
// hit both stores, a graph write failure never touches the project mirror or
// the counters, and LinkGlobal projects the whole membership (marker set only
// after the pass). The graph here is a second temp file — the production
// shape at <data>/assets/graph.db.

import (
	"testing"
	"time"
)

// withdrawnAt is the retraction timestamp the withdrawal tests share.
var withdrawnAt = time.Time{}

// testServiceWithGraph is a project service with the identity graph attached,
// the way attachAssetLibrary wires it.
func testServiceWithGraph(t *testing.T) *Service {
	t.Helper()
	proj := testService(t)
	graphSvc, err := OpenGlobal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = graphSvc.Store.Close() })
	proj.Global = graphSvc.Store
	return proj
}

func TestMirrorFactDoubleWritesIdentityWithoutEvidence(t *testing.T) {
	proj := testServiceWithGraph(t)
	uris := []string{"evidence/original.pb", "evidence/second.json"}
	if !proj.MirrorFact("p1", fact("host", "10.0.0.5", 1), uris) {
		t.Fatal("MirrorFact not mirrored")
	}
	// The project store carries the evidence list; the graph carries none.
	projRoots, _ := proj.Store.Roots()
	if len(projRoots) != 1 {
		t.Fatalf("project roots = %d", len(projRoots))
	}
	projSrcs, _ := proj.Store.Sources(projRoots[0].ID)
	if len(projSrcs) != 1 || len(projSrcs[0].Evidence) != 2 {
		t.Fatalf("project sources lost evidence: %+v", projSrcs)
	}
	graphRoots, err := proj.Global.Roots()
	if err != nil || len(graphRoots) != 1 {
		t.Fatalf("graph roots = %+v, %v; want the identity mirrored", graphRoots, err)
	}
	if graphRoots[0].Type != projRoots[0].Type || graphRoots[0].Key != projRoots[0].Key {
		t.Fatalf("identity mismatch: graph %v/%q vs project %v/%q",
			graphRoots[0].Type, graphRoots[0].Key, projRoots[0].Type, projRoots[0].Key)
	}
	graphSrcs, _ := proj.Global.Sources(graphRoots[0].ID)
	if len(graphSrcs) != 1 || len(graphSrcs[0].Evidence) != 0 {
		t.Fatalf("graph sources must carry no evidence: %+v", graphSrcs)
	}
	if graphSrcs[0].ProjectID != "p1" {
		t.Fatalf("graph provenance = %q, want p1", graphSrcs[0].ProjectID)
	}
}

func TestMirrorFactWithdrawalWithdrawsBothStores(t *testing.T) {
	proj := testServiceWithGraph(t)
	f := fact("host", "10.0.0.5", 1)
	if !proj.MirrorFact("p1", f, nil) {
		t.Fatal("MirrorFact not mirrored")
	}
	// The withdrawn fact flips only this one source, in both stores; the
	// identity rows stay.
	f.RetractedAt = &withdrawnAt
	proj.MirrorFact("p1", f, nil)
	graphRoots, _ := proj.Global.Roots()
	if len(graphRoots) != 1 {
		t.Fatalf("graph roots after withdrawal = %d, want the identity kept", len(graphRoots))
	}
	graphSrcs, _ := proj.Global.Sources(graphRoots[0].ID)
	if len(graphSrcs) != 1 || graphSrcs[0].Status != "withdrawn" {
		t.Fatalf("graph sources after withdrawal = %+v, want withdrawn", graphSrcs)
	}
}

// A closed graph store fails every write: the project mirror keeps working,
// the counters stay truthful, and the link marker is cleared so the next
// attach re-projects the whole membership.
func TestMirrorFactSurvivesAGraphFailure(t *testing.T) {
	proj := testServiceWithGraph(t)
	if err := proj.Store.SetMeta(globalLinkedMarker, "2026-12-16T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := proj.Global.Close(); err != nil {
		t.Fatal(err)
	}
	if !proj.MirrorFact("p1", fact("host", "10.0.0.6", 1), nil) {
		t.Fatal("a graph failure must not fail the project mirror")
	}
	if proj.Mirrored() != 1 {
		t.Fatalf("mirrored = %d, want the fact counted", proj.Mirrored())
	}
	if GlobalLinked(proj) {
		t.Fatal("the graph failure must unmark the global link")
	}
	roots, err := proj.Store.Roots()
	if err != nil || len(roots) != 1 {
		t.Fatalf("project roots = %+v, %v", roots, err)
	}
}

func TestLinkGlobalProjectsMembershipIdempotently(t *testing.T) {
	proj := testServiceWithGraph(t)
	if !proj.MirrorFact("p1", fact("service", "app.example.com:8443", 1), nil) {
		t.Fatal("MirrorFact not mirrored")
	}
	n, err := proj.LinkGlobal("p1")
	if err != nil {
		t.Fatalf("LinkGlobal: %v", err)
	}
	if n == 0 {
		t.Fatal("LinkGlobal projected nothing")
	}
	if !GlobalLinked(proj) {
		t.Fatal("LinkGlobal finished without its marker")
	}
	// The chain lands parents-first with the parent resolved by its pair:
	// service → subdomain → root domain.
	roots, _ := proj.Global.Roots()
	if len(roots) != 1 {
		t.Fatalf("graph roots = %d, want the root domain", len(roots))
	}
	children, _ := proj.Global.Children(roots[0].ID)
	if len(children) == 0 {
		t.Fatal("the chain under the root is missing")
	}
	// Idempotent: relinking the same membership is a no-op beyond upserts.
	before, _ := proj.Global.Roots()
	if _, err := proj.LinkGlobal("p1"); err != nil {
		t.Fatal(err)
	}
	after, _ := proj.Global.Roots()
	if len(before) != 1 || len(after) != 1 || before[0].ID != after[0].ID {
		t.Fatalf("relink moved the identity row: %d → %d", before[0].ID, after[0].ID)
	}
}

// The backfill path (old projects) links after the pass; a fresh project
// mirrors live facts into the graph immediately, so the link finds them
// already there and the upserts converge.
func TestBackfillThenLinkGlobalCoversOldProjects(t *testing.T) {
	p := ledgerFixture(t)
	if _, err := p.Store.AddFact(ledgerFact("host", "old.example.com")); err != nil {
		t.Fatal(err)
	}
	graphSvc, err := OpenGlobal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = graphSvc.Store.Close() })
	svc := testService(t)
	svc.Global = graphSvc.Store
	if svc.Global == nil {
		t.Fatal("graph not attached")
	}
	// Simulate the attach flow for an old project: backfill owes, link marker
	// missing.
	if !NeedsBackfill(svc) {
		t.Fatal("a fresh library must owe its backfill")
	}
	if GlobalLinked(svc) {
		t.Fatal("an unlinked project must not carry the marker")
	}
	if facts := svc.Backfill(p.ID, p.Store); facts != 1 {
		t.Fatalf("backfill = %d facts, want 1", facts)
	}
	if _, err := svc.LinkGlobal(p.ID); err != nil {
		t.Fatal(err)
	}
	if !GlobalLinked(svc) {
		t.Fatal("the link pass finished without its marker")
	}
	// The backfilled chain: root_domain example.com + subdomain
	// old.example.com|, both attached to the project.
	roots, _ := svc.Global.Roots()
	if len(roots) != 1 || roots[0].Key != "example.com" {
		t.Fatalf("graph roots = %+v, want the chain's root domain", roots)
	}
	members, err := svc.Global.MemberAssets(p.ID)
	if err != nil || len(members) != 2 {
		t.Fatalf("graph members = %+v, %v; want the whole chain", members, err)
	}
	if members[0].ParentID != 0 || members[1].ParentID != members[0].ID {
		t.Fatalf("graph member parents wrong: %+v", members)
	}
}

// Without a graph, every global-facing call is a no-op: the nil-Global
// service behaves exactly like before the graph existed.
func TestNilGlobalDegradesToProjectOnly(t *testing.T) {
	proj := testService(t)
	if !proj.MirrorFact("p1", fact("host", "10.0.0.5", 1), nil) {
		t.Fatal("MirrorFact not mirrored")
	}
	w := fact("host", "10.0.0.5", 1)
	w.RetractedAt = &withdrawnAt
	proj.MirrorFact("p1", w, nil) // must not panic on the nil graph
	if n, err := proj.LinkGlobal("p1"); n != 0 || err != nil {
		t.Fatalf("LinkGlobal without a graph = %d, %v; want a no-op", n, err)
	}
	if GlobalLinked(proj) {
		t.Fatal("no graph, no marker")
	}
}

// ResetProject in the shell's rebuild flow: the project's rows go, other
// projects keep theirs, and the identity rows (and their ids) stay put.
func TestGlobalResetProjectKeepsOtherProjectsRows(t *testing.T) {
	proj := testServiceWithGraph(t)
	if !proj.MirrorFact("p1", fact("host", "10.0.0.5", 1), nil) {
		t.Fatal("MirrorFact not mirrored")
	}
	// A second project's fact mirrors the same identity through the same
	// graph (the production shape: one graph, many project services).
	if !proj.MirrorFact("p2", fact("host", "10.0.0.5", 1), nil) {
		t.Fatal("second project's MirrorFact not mirrored")
	}
	graphRoots, _ := proj.Global.Roots()
	if len(graphRoots) != 1 {
		t.Fatalf("graph roots = %d, want one shared identity", len(graphRoots))
	}
	if err := proj.Global.ResetProject("p1"); err != nil {
		t.Fatal(err)
	}
	if _, err := proj.Global.MemberAssets("p1"); err != nil {
		t.Fatal(err)
	}
	members, err := proj.Global.MemberAssets("p2")
	if err != nil || len(members) != 1 {
		t.Fatalf("p2 members after reset = %+v, %v; want kept", members, err)
	}
	// The identity row keeps its id across the reset.
	roots, _ := proj.Global.Roots()
	if len(roots) != 1 || roots[0].ID != graphRoots[0].ID {
		t.Fatalf("identity row moved: %d → %d", graphRoots[0].ID, roots[0].ID)
	}
}
