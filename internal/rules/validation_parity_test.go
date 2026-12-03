package rules

// The console and the node must accept and reject the same structural shapes
// for the kinds the brick already applies (fingers, POCs, dictionaries). The
// node side runs the real brick over a real engine set; the shell side runs the
// console's Put. The reason strings differ by language; the verdict is what
// aligns. The five kinds the engine side is landing (spray rules and keywords, extract, proton,
// proton filters) have no node parser in this checkout, so their table is
// shell-only and named "待核对" in the report. The four per-call kinds are not
// library kinds at all and are covered by the write-path refusal test.

import (
	"context"
	"testing"

	"github.com/chainreactors/cyber/core/extension"
	"github.com/chainreactors/cyber/core/hooks"
	"github.com/chainreactors/cyber/core/telemetry"
	rulesext "github.com/chainreactors/cyber/exts/4zrules"
	rulesconfig "github.com/chainreactors/cyber/exts/4zrules/config"
	engineresources "github.com/chainreactors/cyber/tools/resources"
	"github.com/chainreactors/cyber/tools/scan/engine"
	"github.com/chainreactors/sdk/pkg/association"
)

const parityPOC = `id: parity-poc
info:
  name: parity
  severity: info
http:
  - method: GET
    path:
      - "{{BaseURL}}/"
    matchers:
      - type: status
        status:
          - 200
`

const parityFinger = `- name: parity-finger
  rule:
    - regexps:
        body:
          - parity-marker
`

// A proton template's file requests are what the proton parser consumes; a
// template without one is refused by the node and by the shell.
const parityProton = `id: parity-proton
info:
  name: parity
file:
  - extensions:
      - all
    matchers:
      - type: word
        words:
          - parity-marker
`

func engineBrick(t *testing.T) *rulesext.Extension {
	t.Helper()
	resources, err := engineresources.Init(context.Background(), engineresources.Options{})
	if err != nil {
		t.Fatal(err)
	}
	set := &engine.Set{Fingers: resources.Fingers, Neutron: resources.Neutron, Resources: resources, Index: association.NewIndex()}
	set.Index.BuildWithFingers(set.Fingers.Fingers(), set.Fingers.Aliases(), set.Neutron.Get())
	brick := rulesext.New(rulesconfig.Config{Dir: t.TempDir()})
	graph, err := extension.New(
		extension.Provided[telemetry.Logger](telemetry.NopLogger()),
		extension.Provided[*engine.Set](set),
		extension.Provided[*hooks.Registry](hooks.New()),
		brick,
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := graph.Load(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = graph.Close(context.Background()) })
	return brick
}

func TestStructuralValidationMatchesTheNode(t *testing.T) {
	brick := engineBrick(t)
	for _, tc := range []struct {
		name   string
		kind   string
		shell  string
		body   string
		accept bool
	}{
		{"dict empty", "dicts", "dicts/gen/parity.txt", "", false},
		{"dict whitespace", "dicts", "dicts/gen/parity.txt", " \n\t\n", false},
		{"dict words", "dicts", "dicts/gen/parity.txt", "alpha\nbeta\n", true},
		{"poc empty", "pocs", "pocs/gen/parity.yaml", "", false},
		{"poc bad yaml", "pocs", "pocs/gen/parity.yaml", "id: [\n", false},
		{"poc no id", "pocs", "pocs/gen/parity.yaml", "info:\n  name: no id\n", false},
		{"poc valid", "pocs", "pocs/gen/parity.yaml", parityPOC, true},
		{"finger empty", "fingers", "fingers/gen/parity.yaml", "", false},
		{"finger empty list", "fingers", "fingers/gen/parity.yaml", "[]\n", false},
		{"finger bad yaml", "fingers", "fingers/gen/parity.yaml", "- name: [\n", false},
		{"finger no name", "fingers", "fingers/gen/parity.yaml", "- rule:\n    - regexps:\n        body:\n          - marker\n", false},
		{"finger valid", "fingers", "fingers/gen/parity.yaml", parityFinger, true},
		{"spray rule empty", "spray-rules", "spray-rules/gen/parity.rule", "", false},
		{"spray rule line", "spray-rules", "spray-rules/gen/parity.rule", "l\n", true},
		{"spray common empty", "spray-common", "spray-common/gen/parity.yaml", "", false},
		{"spray common mapping", "spray-common", "spray-common/gen/parity.yaml", "keywords:\n  - one\n", true},
		{"spray common list", "spray-common", "spray-common/gen/parity.yaml", "- one\n- two\n", false},
		{"extract empty", "extract", "extract/gen/parity.yaml", "[]\n", false},
		{"extract no name", "extract", "extract/gen/parity.yaml", "- pattern: x\n", false},
		{"extract named", "extract", "extract/gen/parity.yaml", "- name: title\n  pattern: x\n", true},
		{"proton no id", "proton/keys", "proton/keys/gen/parity.yaml", "info:\n  name: x\n", false},
		{"proton no file", "proton/keys", "proton/keys/gen/parity.yaml", "id: parity\ninfo:\n  name: parity\n", false},
		{"proton multi", "proton/keys", "proton/keys/gen/parity.yaml", "- id: first\n  file:\n    - extensions: [all]\n- id: second\n  file:\n    - extensions: [all]\n", false},
		{"proton valid", "proton/keys", "proton/keys/gen/parity.yaml", parityProton, true},
		{"proton filters empty", "proton-filters", "proton-filters/gen/parity.yaml", "", false},
		{"proton filters unknown key", "proton-filters", "proton-filters/gen/parity.yaml", "exclude:\n  - .*\n", false},
		{"proton filters extensions", "proton-filters", "proton-filters/gen/parity.yaml", "always:\n  - .hotx\n", true},
		{"proton filters directories", "proton-filters", "proton-filters/gen/parity.yaml", "skip:\n  - hotdir\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shell := New(t.TempDir())
			_, shellErr := shell.Put(tc.shell, tc.body, "")
			shellAccepted := shellErr == nil
			uploadAccepted := shellUploadVerdict(t, tc.shell, tc.body)
			importAccepted := shellImportVerdict(t, tc.shell, tc.body)

			verdict, brickErr := brick.Put(context.Background(), tc.kind, "parity", []byte(tc.body), nil)
			nodeAccepted := brickErr == nil && verdict.State != "failed"

			if shellAccepted != tc.accept || uploadAccepted != tc.accept || importAccepted != tc.accept || nodeAccepted != tc.accept {
				t.Fatalf("shell Put=%v (%v) upload=%v import=%v, node=%v (%v, %s: %s), want accepted=%v",
					shellAccepted, shellErr, uploadAccepted, importAccepted, nodeAccepted, brickErr, verdict.State, verdict.Reason, tc.accept)
			}
		})
	}
}
