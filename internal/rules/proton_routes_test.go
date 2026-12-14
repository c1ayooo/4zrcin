package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The brick loads proton templates only from proton/<keys|spray|spray-proton>/;
// the shell's registry has to address the same three routes. A flat
// proton/<file>.yaml is the legacy layout: readable and deletable, never a
// write target.
const protonTemplate = "id: proton-key\ninfo:\n  name: Proton Key\nfile:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - proton-marker\n"

func TestProtonWritesRequireARoute(t *testing.T) {
	s := library(t)
	for _, path := range []string{"proton/flat.yaml", "proton/gen/flat.yaml", "proton/badroute/flat.yaml"} {
		if _, err := s.Put(path, protonTemplate, ""); err == nil || !strings.Contains(err.Error(), "proton/<路由>") {
			t.Fatalf("Put(%s) = %v, want the three-route refusal", path, err)
		}
	}
	if _, err := DerivePath("proton", protonTemplate, "", "flat"); err == nil || !strings.Contains(err.Error(), "proton/<路由>") {
		t.Fatalf("DerivePath(proton, no route) = %v, want the three-route refusal", err)
	}
	if _, err := DerivePath("proton", protonTemplate, "badroute", "flat"); err == nil || !strings.Contains(err.Error(), "keys") {
		t.Fatalf("DerivePath(proton, bad route) = %v, want the route list", err)
	}

	for _, route := range protonRoutes {
		content := "id: proton-" + route + "\ninfo:\n  name: Proton " + route + "\nfile:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - marker\n"
		path, err := DerivePath("proton", content, route, "")
		if err != nil || path != "proton/"+route+"/proton-"+route+".yaml" {
			t.Fatalf("DerivePath(proton, %s) = %q, %v", route, path, err)
		}
		if _, err := s.Put(path, content, ""); err != nil {
			t.Fatalf("Put(%s) = %v", path, err)
		}
		rows, _, err := s.List(ListOptions{Kind: KindProton})
		if err != nil {
			t.Fatal(err)
		}
		row := byName(rows, "Proton "+route)
		if row.Path != path || row.ID != "proton-"+route {
			t.Fatalf("row = %+v, want the routed %s", row, path)
		}
	}
}

func TestProtonFlatFilesStayReadableAndDeletable(t *testing.T) {
	s := library(t)
	flat := filepath.Join(s.Dir, "proton", "old.yaml")
	write(t, flat, protonTemplate)
	legacyGen := filepath.Join(s.Dir, "proton", "gen", "old.yaml")
	write(t, legacyGen, protonTemplate)

	rows, matched, err := s.List(ListOptions{Kind: KindProton})
	if err != nil || matched != 2 || len(rows) != 2 {
		t.Fatalf("List(proton) = %d rows matched %d err %v, want the two legacy files", len(rows), matched, err)
	}
	for _, path := range []string{"proton/old.yaml", "proton/gen/old.yaml"} {
		if _, err := s.Content(ContentRef{Origin: OriginInstance, Path: path}); err != nil {
			t.Fatalf("Content(%s) = %v, want the legacy file readable", path, err)
		}
	}
	if err := s.Delete("proton/old.yaml", revision([]byte(protonTemplate))); err != nil {
		t.Fatalf("Delete(flat) = %v", err)
	}
}

func TestProtonGeneratedOriginFollowsTheRoute(t *testing.T) {
	for path, want := range map[string]string{
		"proton/keys/x.yaml":        OriginInstance,
		"proton/keys/gen/x.yaml":    OriginGenerated,
		"proton/spray/gen/x.yaml":   OriginGenerated,
		"proton/gen/x.yaml":         OriginGenerated,
		"proton-filters/gen/x.yaml": OriginGenerated,
	} {
		if got := originOf(path); got != want {
			t.Fatalf("originOf(%s) = %q, want %q", path, got, want)
		}
	}
}

func TestProtonPromoteKeepsTheRoute(t *testing.T) {
	s := library(t)
	write(t, filepath.Join(s.Dir, "proton", "keys", "gen", "promoted.yaml"), protonTemplate)
	promotion, err := s.Promote("proton/keys/gen/promoted.yaml", revision([]byte(protonTemplate)))
	if err != nil {
		t.Fatal(err)
	}
	if promotion.To != "proton/keys/promoted.yaml" {
		t.Fatalf("promotion = %+v, want the same route", promotion)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "proton", "keys", "promoted.yaml")); err != nil {
		t.Fatalf("promoted file missing: %v", err)
	}
	if _, err := s.Promote("proton/gen/flat.yaml", "rev"); err == nil || !strings.Contains(err.Error(), "proton/<路由>") {
		t.Fatalf("promoting a flat generated file = %v, want the three-route refusal", err)
	}
}

func TestProtonUploadAndImportGoThroughRoutes(t *testing.T) {
	routeBody := zipOf(t, map[string]string{"proton/keys/routed.yaml": protonTemplate})
	flatBody := zipOf(t, map[string]string{"proton/flat.yaml": protonTemplate})

	s := library(t)
	report := mustUpload(t, s, UploadOptions{Name: "route.zip", Data: routeBody})
	if got := actionOf(t, report, "proton/keys/routed.yaml"); got.Action != ActionImported {
		t.Fatalf("routed upload = %+v, want imported", got)
	}
	flat := mustUpload(t, s, UploadOptions{Name: "flat.zip", Data: flatBody})
	if got := actionOf(t, flat, "proton/flat.yaml"); got.Action != ActionFailed || !strings.Contains(got.Reason, "proton/<路由>") {
		t.Fatalf("flat upload = %+v, want the three-route refusal", got)
	}

	src := t.TempDir()
	write(t, filepath.Join(src, "proton", "keys", "imported.yaml"), protonTemplate)
	write(t, filepath.Join(src, "proton", "flat.yaml"), protonTemplate)
	res, err := s.Import(src, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 1 || res.Skipped != 1 || !strings.Contains(res.Errors[0], "proton/<路由>") {
		t.Fatalf("import = %+v, want the routed file imported and the flat one skipped", res)
	}

	// A bare file with kind=proton needs the route too; the route travels in
	// the category field. A fresh library keeps the identity out of the files
	// the routed archive already landed.
	fresh := library(t)
	bareContent := "id: bare-key\ninfo:\n  name: Bare Key\nfile:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - marker\n"
	bare := mustUpload(t, fresh, UploadOptions{Name: "bare.yaml", Kind: KindProton, Data: []byte(bareContent)})
	if got := actionOf(t, bare, "bare.yaml"); got.Action != ActionFailed || !strings.Contains(got.Reason, "proton/<路由>") {
		t.Fatalf("bare upload without a route = %+v, want the three-route refusal", got)
	}
	routed := mustUpload(t, fresh, UploadOptions{Name: "bare.yaml", Kind: KindProton, Category: "spray", Data: []byte(bareContent)})
	if got := actionOf(t, routed, "bare.yaml"); got.Action != ActionImported || got.Target != "proton/spray/bare.yaml" {
		t.Fatalf("bare upload with a route = %+v, want proton/spray/bare.yaml", got)
	}
}

// The node writes builtin-proton.json and files[].kind=proton; the shell has
// to read both, with the id as the identity and the route in the path.
func TestProtonBuiltinManifestAndStateAreParsed(t *testing.T) {
	dir := t.TempDir()
	node := filepath.Join(dir, NodeDir)
	write(t, filepath.Join(node, builtinFingersHTTP), "[]")
	write(t, filepath.Join(node, builtinFingersSocket), "[]")
	write(t, filepath.Join(node, builtinPOCs), "[]")
	write(t, filepath.Join(node, "builtin-proton.json"),
		`{"items":[{"name":"Key Template","id":"key-tpl","lines":1},{"name":"Spray Template","id":"spray-tpl","lines":1}]}`)
	write(t, filepath.Join(node, nodeState),
		`{"brick":4,"available":true,"builtin":{"proton":2},"files":[{"path":"proton/keys/instance.yaml","kind":"proton","source":"operator","state":"applied","lines":1}]}`)
	write(t, filepath.Join(dir, "proton", "keys", "instance.yaml"), protonTemplate)

	s := New(dir)
	rows, matched, err := s.List(ListOptions{Kind: KindProton})
	if err != nil {
		t.Fatal(err)
	}
	if matched != 3 || len(rows) != 3 {
		t.Fatalf("proton rows = %d matched %d, want two built-ins and one instance", len(rows), matched)
	}
	instance := byName(rows, "Proton Key")
	if instance.Path != "proton/keys/instance.yaml" || instance.NodeKind != "proton" || instance.State != "applied" {
		t.Fatalf("instance row = %+v, want the node's kind and state", instance)
	}
	builtin := byName(rows, "Key Template")
	if builtin.Origin != OriginBuiltin || builtin.ID != "key-tpl" {
		t.Fatalf("builtin row = %+v, want the manifest id", builtin)
	}
	meta, err := s.Meta()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Builtin[KindProton] != 2 {
		t.Fatalf("builtin counts = %v, want proton:2", meta.Builtin)
	}
}

func TestProtonKindCarriesItsRoutes(t *testing.T) {
	spec, ok := KindByID(KindProton)
	if !ok || strings.Join(spec.Routes, ",") != "keys,spray,spray-proton" {
		t.Fatalf("proton spec = %+v, want the three routes", spec)
	}
}
