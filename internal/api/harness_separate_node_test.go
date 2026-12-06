package api

// Real-harness integration for the separate-case node (input seeding, evidence
// return) and the fence scope rules riding the same turn (docs/01-architecture
// §11/§12). Everything runs against the real Hub and scan binaries with a
// synthetic model: no external model, no external target. Opt in with
// ZRCIN_HARNESS_BIN and ZRCIN_SCAN_BIN; without them the tests skip.
//
// The node under test is a SECOND scan process started by the test itself, so
// the test controls its flags (--evidence --observe http) and its working
// directory — the control plane's case directory lives in another temp tree,
// which is exactly the deployment a shared_case=false node declares.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/c1ayooo/4zrcin/internal/skills"
	"github.com/c1ayooo/4zrcin/internal/traffic"
)

// seedMarker keys the separate-case round's scripted model; the fence rounds
// key on per-fixture nonces (they overlap through the briefs' running-intent
// list, so a shared marker let one round answer for another).
const seedMarker = "TW-SEED-CASE"

// fixtureModel answers the harness like an OpenAI-compatible provider. A call
// whose latest user message carries one of the markers gets one scripted tool
// call per round (first the facts line, then the proof file, then the curl,
// then a plain stop); anything else finishes the turn.
type fixtureModel struct {
	mu          sync.Mutex
	calls       map[string]int
	target      string // the loopback URL the fence subtests curl
	shadowNonce string // per-round script keys planted in the intent titles
	blockNonce  string
}

func (m *fixtureModel) note(marker string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.calls == nil {
		m.calls = map[string]int{}
	}
	m.calls[marker]++
	return m.calls[marker]
}

func (m *fixtureModel) setTarget(url string) {
	m.mu.Lock()
	m.target = url
	m.mu.Unlock()
}

func (m *fixtureModel) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool   `json:"stream"`
			Model    string `json:"model"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Logf("fixture model: bad request: %v", err)
		}
		last := ""
		for _, msg := range req.Messages {
			if msg.Role == "user" {
				last = string(msg.Content)
			}
		}
		// The script keys on the nonce this test planted in the intent title.
		// Titles leak across briefs (a still-running direction is listed for
		// its peers), so a shared marker would let one round answer for
		// another; the nonces are unique per round.
		marker, nth := "", 0
		for _, candidate := range []string{seedMarker, m.shadowNonce, m.blockNonce} {
			if strings.Contains(last, candidate) {
				marker, nth = candidate, m.note(candidate)
				break
			}
		}
		var plan *toolCallPlan
		t.Logf("fixture model %s %s: stream=%t marker=%q nth=%d", time.Now().Format("15:04:05.000"), r.URL.Path, req.Stream, marker, nth)
		switch {
		case marker == seedMarker && nth == 1:
			// The declaration line the settlement ingests, written on the node
			// with the shell so the process-diff relay carries it (the write
			// tool's sidecar rides the in-band relay asserted separately
			// below).
			plan = &toolCallPlan{
				Name:     "bash",
				Args:     quoteJSON(`printf '%s\n' '{"kind":"note","title":"` + seedMarker + `-FACT","summary":"节点侧写入的观察线","doc":"由真实 scan 经证据边车回传","confidence":"observed"}' > .zrcin/facts.jsonl`),
				Template: `{"command":%s}`,
			}
		case marker == seedMarker && nth == 2:
			plan = &toolCallPlan{
				Name:     "bash",
				Args:     quoteJSON(`mkdir -p raw && printf 'TW-EVIDENCE-PROOF-BYTES\n' > raw/proof.txt`),
				Template: `{"command":%s}`,
			}
		case marker == seedMarker && nth == 3:
			// The in-band relay: the write tool's own file access ships its
			// sidecar directly (no process snapshot involved). The path stays
			// at the workspace root — the write tool does not create missing
			// parent directories.
			plan = &toolCallPlan{
				Name:     "write",
				Args:     quoteJSON("TW-EVIDENCE-INBAND-BYTES\n"),
				Template: `{"path":"proof-inband.txt","content":%s}`,
			}
		case (marker == m.shadowNonce || marker == m.blockNonce) && nth == 1:
			m.mu.Lock()
			target := m.target
			m.mu.Unlock()
			plan = &toolCallPlan{
				Name:     "bash",
				Args:     quoteJSON("curl -s -m 15 " + target + "/tw-fence"),
				Template: `{"command":%s}`,
			}
		}
		writeModelResponse(w, req.Stream, req.Model, plan)
	}
}

type toolCallPlan struct {
	Name     string
	Args     string // a JSON string (the encoded arguments value)
	Template string // the arguments object with %s where the encoded value goes
}

// writeModelResponse answers streaming and non-streaming requests in the same
// shape: one scripted tool call, or a plain assistant stop.
func writeModelResponse(w http.ResponseWriter, stream bool, model string, plan *toolCallPlan) {
	arguments := ""
	if plan != nil {
		arguments = fmt.Sprintf(plan.Template, plan.Args)
	}
	usage := `"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11}`
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		if plan == nil {
			_, _ = fmt.Fprintf(w, `{"id":"fixture","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"fixture complete"},"finish_reason":"stop"}],%s}`, model, usage)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"fixture","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"","tool_calls":[{"id":"call-1","type":"function","function":{"name":%q,"arguments":%s}}]},"finish_reason":"tool_calls"}],%s}`, model, plan.Name, quoteJSON(arguments), usage)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if plan == nil {
		_, _ = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture complete\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],%s}\n\ndata: [DONE]\n\n", model, model, usage)
		return
	}
	_, _ = fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"type\":\"function\",\"function\":{\"name\":%q,\"arguments\":%s}}]},\"finish_reason\":null}]}\n\ndata: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"tool_calls\"}],%s}\n\ndata: [DONE]\n\n", model, plan.Name, quoteJSON(arguments), usage)
}

func quoteJSON(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// separateCaseFixture starts one Hub with its own local scan and one worker
// scan declared shared_case=false. The worker runs with --evidence (evidence
// return) and --observe http (captured flows with verdict sidecars), in its
// own directory tree so nothing is shared with the control plane's cases.
type separateCaseFixture struct {
	s           *Server
	hub         *host.Host
	worker      string // the worker scan's agent id
	nodeDir     string // the worker's working directory (the node side of the world)
	model       *fixtureModel
	shadowNonce string // the fence rounds' unique intent-title nonces
	blockNonce  string
}

func startSeparateCaseFixture(t *testing.T, ctx context.Context) *separateCaseFixture {
	t.Helper()
	hubBin, scanBin := os.Getenv("ZRCIN_HARNESS_BIN"), os.Getenv("ZRCIN_SCAN_BIN")
	if hubBin == "" || scanBin == "" {
		t.Skip("set ZRCIN_HARNESS_BIN and ZRCIN_SCAN_BIN for the real separate-case/fence harness check")
	}
	nonce := fmt.Sprintf("%08x", time.Now().UnixNano())
	f := &separateCaseFixture{
		model: &fixtureModel{
			shadowNonce: "twfx-shadow-" + nonce,
			blockNonce:  "twfx-block-" + nonce,
		},
	}
	gateway := httptest.NewServer(f.model.handler(t))

	s, _, _ := newCommanderServer(t)
	f.s = s
	dir := filepath.Dir(s.DataDir)
	skillDir := filepath.Join(dir, "fixture-skills")
	installed, err := skills.Ensure(skillDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Skills, s.SkillsDir = installed, skillDir
	s.Collab = collab.NewRegistry(time.Hour)
	config := filepath.Join(dir, "fixture.yaml")
	if err := os.WriteFile(config, []byte(fmt.Sprintf("llm:\n  provider: openai\n  base_url: %s/v1\n  api_key: fixture-key\n  model: fixture-model\n", gateway.URL)), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := host.Start(ctx, host.Config{Bin: hubBin, NodeBin: scanBin, Dir: dir, Args: []string{"--config", config}, DropEnvPrefixes: []string{"CYBER_"}, RequireProvider: true, ReadyTimeout: 30 * time.Second, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	f.hub = h

	// The worker scan: a separate process, its own directory, evidence return
	// and HTTP capture switched on. This is the second node of the deployment.
	f.nodeDir = t.TempDir()
	// The node id must be hex (the Hub's ioa hooks reject anything else), the
	// shape the native multi-scan fixture uses.
	worker := fmt.Sprintf("%032x", time.Now().UnixNano())
	endpoint, _ := url.Parse(h.Endpoint())
	endpoint.User = url.User(h.Token())
	logFile, err := os.Create(filepath.Join(f.nodeDir, "worker.log"))
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(ctx, scanBin, "agent", "--transport", "web", "--server-url", endpoint.String(),
		"--node-id", worker, "--node-name", "tw-worker", "--config", config,
		"--observe", "http", "--evidence", "--timeout", "0")
	child.Dir = f.nodeDir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "CYBER_") {
			child.Env = append(child.Env, entry)
		}
	}
	child.Stdout, child.Stderr = logFile, logFile
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	f.worker = worker
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
		_ = logFile.Close()
		h.Stop()
		gateway.Close()
	})

	// The registry names the worker explicitly: a shared_case=false node, which
	// is what dispatch keys the seeding and the node-local workspace on.
	falsy := false
	registry, err := node.New([]node.Spec{
		{ID: "local", AOP: h.Endpoint(), Token: h.Token(), Agent: h.Agent()},
		{ID: "remote", AOP: h.Endpoint(), Token: h.Token(), Agent: worker, SharedCase: &falsy, Note: "不共享目录的测试节点"},
	}, "local")
	if err != nil {
		t.Fatal(err)
	}
	s.Exec = registry.Executor(0)
	s.LocalNode, s.LocalHostStatus = "local", h.Status
	if err := s.Project.SetNodeBinding([]string{"local", "remote"}, "remote"); err != nil {
		t.Fatal(err)
	}
	return f
}

// waitNodeReady polls until the worker scan shows up on the Hub; the worker
// log rides the failure so「没起来」is distinguishable from「还没起来」.
func (f *separateCaseFixture) waitNodeReady(t *testing.T, ctx context.Context) {
	t.Helper()
	client := aop.New(f.hub.Endpoint(), f.hub.Token())
	waitFor(t, 30*time.Second, func() bool {
		agents, err := client.Agents(ctx)
		if err != nil {
			return false
		}
		for _, a := range agents {
			if a.ID == f.worker {
				return true
			}
		}
		return false
	}, func() string { return "worker scan 未上线\n" + workerLog(f.nodeDir) })
}

// dispatchIntent runs one intent through the full API dispatch path (input
// packing included) and returns the run id. The title carries the fixture
// marker, which is how the scripted model recognizes the round.
func (f *separateCaseFixture) dispatchIntent(t *testing.T, title string, maxTurns int) (intentID, runID string) {
	t.Helper()
	in, err := f.s.Store.CreateIntent(model.Intent{Title: title, Node: "remote", MaxTurns: maxTurns})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	return in.ID, run
}

func (f *separateCaseFixture) runJournalPath(runID string) string {
	return filepath.Join(f.s.DataDir, "runs", runID+".jsonl")
}

// journalTail returns the journal's last lines for failure diagnostics.
func (f *separateCaseFixture) journalTail(runID string) string {
	raw, err := os.ReadFile(f.runJournalPath(runID))
	if err != nil {
		return fmt.Sprintf("journal 读取失败：%v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return "journal 末尾：\n" + strings.Join(lines, "\n")
}

// dumpTrees lists the control-plane case tree and the node-side tree, so a
// failed wait names exactly which side is missing which file.
func (f *separateCaseFixture) dumpTrees(intentID string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "控制面案例目录 %s：\n", filepath.Join(f.s.CaseRoot, intentID))
	_ = filepath.WalkDir(filepath.Join(f.s.CaseRoot, intentID), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		return nil
	})
	fmt.Fprintf(&b, "节点工作目录 %s：\n", f.nodeDir)
	_ = filepath.WalkDir(f.nodeDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasSuffix(p, "fixture.yaml") {
			fmt.Fprintf(&b, "  %s\n", p)
		}
		return nil
	})
	return b.String()
}

// emitterOf names which scan ran the turn: the block verdict only exists when
// the turn landed on the worker (--observe http), not the local scan.
func (f *separateCaseFixture) emitterOf(runID string) string {
	var session, emitter string
	if raw, err := os.ReadFile(f.runJournalPath(runID)); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			var row struct {
				Kind    string `json:"kind"`
				Emitter string `json:"emitter"`
			}
			if json.Unmarshal([]byte(line), &row) == nil && row.Kind == "session_started" && row.Emitter != "" {
				emitter = row.Emitter
			}
			if json.Unmarshal([]byte(line), &row) == nil && row.Kind == "prompt" && session == "" {
				var withSession struct {
					SessionID string `json:"session_id"`
				}
				if json.Unmarshal([]byte(line), &withSession) == nil {
					session = withSession.SessionID
				}
			}
		}
	}
	return fmt.Sprintf("本轮会话 %s 的执行节点 emitter=%q（worker=%q）", session, emitter, f.worker)
}

func workerLog(nodeDir string) string {
	raw, err := os.ReadFile(filepath.Join(nodeDir, "worker.log"))
	if err != nil {
		return fmt.Sprintf("worker.log 读取失败：%v", err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return "worker.log 末尾：\n" + strings.Join(lines, "\n")
}

// A declared shared_case=false node takes this turn's inputs as a CaseSeed
// payload: the node-side workspace must hold the archived brief, the
// collaboration identity and the staged skills byte for byte; the files the
// executor writes there come back through the evidence sidecar; and the
// returned facts.jsonl line settles into the ledger as a note.
func TestHarnessSeparateCaseSeedsInputsAndReturnsEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	f := startSeparateCaseFixture(t, ctx)
	f.waitNodeReady(t, ctx)

	intentID, runID := f.dispatchIntent(t, seedMarker+" 端到端", 8)
	diag := func() string {
		return f.dumpTrees(intentID) + "\n" + f.journalTail(runID) + "\n" + workerLog(f.nodeDir)
	}
	// The turn ends only after the model made both scripted writes; settlement
	// runs synchronously before the run row is finished.
	waitFor(t, 90*time.Second, func() bool {
		r, ok := f.s.Store.GetRun(runID)
		return ok && (r.Status == model.RunDone || r.Status == model.RunFailed)
	}, func() string { return "run 结束超时（模型两次写文件后未停止）\n" + diag() })
	if r, _ := f.s.Store.GetRun(runID); r.Status != model.RunDone {
		t.Fatalf("run 结束在 %s：%s\n%s", r.Status, r.ExitReason, diag())
	}

	nodeCase := filepath.Join(f.nodeDir, ".zrcin-cases", intentID)

	// A1: the turn's inputs were seeded to the node. The archived brief and the
	// staged skills persist on both sides, so they compare byte for byte; the
	// collaboration identity is a per-run credential the control plane revokes
	// at settlement (removeRunIdentity), so only the node's seeded copy is
	// checked — against this run's identity, not a deleted original.
	seeded := []string{
		filepath.Join(f.s.CaseRoot, intentID, ".zrcin", "briefs", runID+".md"),
		filepath.Join(nodeCase, ".zrcin", "briefs", runID+".md"),
		filepath.Join(f.s.CaseRoot, intentID, ".zrcin", "skills", "collaborate", "SKILL.md"),
		filepath.Join(nodeCase, ".zrcin", "skills", "collaborate", "SKILL.md"),
	}
	waitFor(t, 15*time.Second, func() bool {
		for _, path := range append(append([]string{}, seeded...),
			filepath.Join(nodeCase, ".zrcin", "identity.json"),
			filepath.Join(nodeCase, ".zrcin", "auth")) {
			if _, err := os.Stat(path); err != nil {
				return false
			}
		}
		return true
	}, func() string { return "节点工作目录未出现播种的输入\n" + diag() })
	for i := 0; i < len(seeded); i += 2 {
		want, err := os.ReadFile(seeded[i])
		if err != nil {
			t.Fatalf("控制面缺少播种源 %s：%v\n%s", seeded[i], err, diag())
		}
		got, err := os.ReadFile(seeded[i+1])
		if err != nil {
			t.Fatalf("节点缺少播种文件 %s：%v\n%s", seeded[i+1], err, diag())
		}
		if string(want) != string(got) {
			t.Fatalf("播种内容不一致：%s 与 %s\n%s", seeded[i], seeded[i+1], diag())
		}
	}
	rawIdentity, err := os.ReadFile(filepath.Join(nodeCase, ".zrcin", "identity.json"))
	if err != nil {
		t.Fatalf("节点缺少协作身份：%v\n%s", err, diag())
	}
	var seededIdentity struct {
		IntentID string `json:"intent_id"`
		RunID    string `json:"run_id"`
		APIBase  string `json:"api_base"`
	}
	if err := json.Unmarshal(rawIdentity, &seededIdentity); err != nil ||
		seededIdentity.IntentID != intentID || seededIdentity.RunID != runID || seededIdentity.APIBase == "" {
		t.Fatalf("节点上的协作身份不是本轮的：%q (%v)\n%s", string(rawIdentity), err, diag())
	}
	authLine, err := os.ReadFile(filepath.Join(nodeCase, ".zrcin", "auth"))
	if err != nil || !strings.HasPrefix(strings.TrimSpace(string(authLine)), "Authorization: Bearer ") {
		t.Fatalf("节点上的 auth 头不是可用的凭据行：%q (%v)\n%s", authLine, err, diag())
	}
	staged, err := os.ReadDir(filepath.Join(nodeCase, ".zrcin", "skills"))
	if err != nil || len(staged) == 0 {
		t.Fatalf("节点没有技能暂存目录或为空（%v）\n%s", err, diag())
	}

	// A2: the proof file the model wrote on the node came back through the
	// evidence sidecar, byte for byte, with a kind=evidence journal row.
	proofControl := filepath.Join(f.s.CaseRoot, intentID, "raw", "proof.txt")
	waitFor(t, 15*time.Second, func() bool {
		raw, err := os.ReadFile(proofControl)
		return err == nil && strings.Contains(string(raw), "TW-EVIDENCE-PROOF-BYTES")
	}, func() string { return "证据文件未回传控制面案例目录\n" + diag() })
	nodeProof, _ := os.ReadFile(filepath.Join(nodeCase, "raw", "proof.txt"))
	landed, err := os.ReadFile(proofControl)
	if err != nil || string(landed) != string(nodeProof) {
		t.Fatalf("回传内容不一致：控制面 %q vs 节点 %q\n%s", landed, nodeProof, diag())
	}
	journalHasEvidence := false
	if raw, err := os.ReadFile(f.runJournalPath(runID)); err == nil {
		journalHasEvidence = strings.Contains(string(raw), `"kind":"evidence"`) &&
			strings.Contains(string(raw), `"evidence_path":"raw/proof.txt"`)
	}
	if !journalHasEvidence {
		t.Fatalf("journal 里没有 kind=evidence 的回传记录\n%s", diag())
	}

	// A2b: the write tool's own file access rides the in-band relay — no
	// process snapshot involved. The bytes land identically and the journal
	// names the path. On an unfixed harness the in-band relay panics on every
	// successful write, so this half is what turns red there.
	inbandControl := filepath.Join(f.s.CaseRoot, intentID, "proof-inband.txt")
	waitFor(t, 15*time.Second, func() bool {
		raw, err := os.ReadFile(inbandControl)
		return err == nil && strings.Contains(string(raw), "TW-EVIDENCE-INBAND-BYTES")
	}, func() string { return "write 工具写的文件未回传（in-band 边车未生效）\n" + diag() })
	nodeInband, _ := os.ReadFile(filepath.Join(nodeCase, "proof-inband.txt"))
	landedInband, err := os.ReadFile(inbandControl)
	if err != nil || string(landedInband) != string(nodeInband) {
		t.Fatalf("in-band 回传内容不一致：控制面 %q vs 节点 %q\n%s", landedInband, nodeInband, diag())
	}
	if raw, err := os.ReadFile(f.runJournalPath(runID)); err != nil ||
		!strings.Contains(string(raw), `"evidence_path":"proof-inband.txt"`) {
		t.Fatalf("journal 里没有 write 工具的 kind=evidence 回传记录\n%s", diag())
	}

	// A3: the declaration the model wrote on the node settled into the ledger.
	waitFor(t, 15*time.Second, func() bool {
		for _, fact := range f.s.Store.ListFacts(intentID, 0) {
			if fact.Title == seedMarker+"-FACT" {
				return true
			}
		}
		return false
	}, func() string { return "回传的声明未入账\n" + diag() })
}

// The fence scope rules the dispatch carries judge the executor's requests on
// the node: a shadow row answers with its own rule id and the shadow mark, and
// a block row stops the request before it reaches the target. Both verdicts
// land in the traffic index as captured flows.
func TestHarnessScopeRulesVerdictsRideCapturedFlows(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	f := startSeparateCaseFixture(t, ctx)
	f.waitNodeReady(t, ctx)

	// The local probe is the "attack target": a loopback HTTP listener the
	// executor's curl reaches through the node's egress proxy.
	var targetMu sync.Mutex
	targetHits := 0
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetMu.Lock()
		targetHits++
		targetMu.Unlock()
		_, _ = w.Write([]byte("TW-FENCE-TARGET-OK"))
	}))
	defer probe.Close()
	f.model.setTarget(probe.URL)

	// B4: a shadow table with one host row for the local target.
	shadow := &scoperules.Set{
		Enabled: true, Shadow: true, DefaultAction: "record",
		Rules: []scoperules.Rule{{ID: "tw-shadow-host", Action: "record", Host: "127.0.0.1", Method: "*", PathPrefix: "/"}},
	}
	// B5: the same row, enforced block, shadow off.
	block := &scoperules.Set{
		Enabled: true, DefaultAction: "record",
		Rules: []scoperules.Rule{{ID: "tw-block-host", Action: "block", Host: "127.0.0.1", Method: "*", PathPrefix: "/"}},
	}
	var tableMu sync.Mutex
	current := shadow
	f.s.FenceExtensions = func() ([]*anypb.Any, error) {
		tableMu.Lock()
		defer tableMu.Unlock()
		return scope.TurnExtensions(scope.TurnInput{ScopeRules: current})
	}

	_, runShadow := f.dispatchIntent(t, f.model.shadowNonce+" 围栏影子轮", 5)
	diagShadow := func() string {
		return f.emitterOf(runShadow) + "\n" + f.verdictDump() + "\n" + f.journalTail(runShadow) + "\n" + workerLog(f.nodeDir)
	}
	var shadowRow *traffic.Capture
	waitFor(t, 60*time.Second, func() bool {
		shadowRow = f.findVerdict("tw-shadow-host", "record", true)
		return shadowRow != nil
	}, func() string { return "shadow 判定未进流量索引\n" + diagShadow() })
	if shadowRow.Verdict.RuleID != "tw-shadow-host" || shadowRow.Verdict.Action != "record" || !shadowRow.Verdict.Shadow {
		t.Fatalf("shadow 判定字段不符：%+v", shadowRow.Verdict)
	}

	// The shadow turn settles before the block round starts: a still-running
	// direction's title would ride the next brief (在跑的其他意图) and its
	// verdict already landed — overlapping rounds say nothing new about the
	// fence.
	waitFor(t, 60*time.Second, func() bool {
		r, ok := f.s.Store.GetRun(runShadow)
		return ok && r.Status == model.RunDone
	}, func() string { return "影子轮未结束\n" + f.journalTail(runShadow) })

	// Swap the table to the enforced block and repeat: the request must not
	// reach the target, and the verdict must say block.
	tableMu.Lock()
	current = block
	tableMu.Unlock()
	targetMu.Lock()
	hitsBefore := targetHits
	targetMu.Unlock()
	_, runBlock := f.dispatchIntent(t, f.model.blockNonce+" 围栏拦截轮", 5)
	diagBlock := func() string {
		return f.emitterOf(runBlock) + "\n" + f.verdictDump() + "\n" + f.journalTail(runBlock) + "\n" + workerLog(f.nodeDir)
	}
	var blockRow *traffic.Capture
	waitFor(t, 60*time.Second, func() bool {
		blockRow = f.findVerdict("tw-block-host", "block", false)
		return blockRow != nil
	}, func() string { return "block 判定未进流量索引\n" + diagBlock() })
	targetMu.Lock()
	hitsAfter := targetHits
	targetMu.Unlock()
	if hitsAfter != hitsBefore {
		t.Fatalf("被拦截的请求仍然到达了目标：%d -> %d\n%s", hitsBefore, hitsAfter, diagBlock())
	}
}

// findVerdict reads the traffic index for a captured flow whose verdict names
// the rule, action and shadow mark under test.
func (f *separateCaseFixture) findVerdict(ruleID, action string, shadow bool) *traffic.Capture {
	rows, _, err := traffic.ListCaptures(f.s.CaseRoot, "", "", "", 0, 200)
	if err != nil {
		return nil
	}
	for i := range rows {
		v := rows[i].Verdict
		if v == nil || v.RuleID != ruleID || v.Action != action || v.Shadow != shadow {
			continue
		}
		return &rows[i]
	}
	return nil
}

// verdictDump names every judged flow in the index, so a failed wait shows
// which verdicts DID arrive — the「没生效」evidence, not just the absence.
func (f *separateCaseFixture) verdictDump() string {
	rows, _, err := traffic.ListCaptures(f.s.CaseRoot, "", "", "", 0, 200)
	if err != nil {
		return fmt.Sprintf("流量索引读取失败：%v", err)
	}
	var b strings.Builder
	for i := range rows {
		v := rows[i].Verdict
		if v == nil {
			continue
		}
		fmt.Fprintf(&b, "  %s %s → action=%s rule=%s shadow=%t default_missed=%t\n",
			rows[i].Method, rows[i].URL, v.Action, v.RuleID, v.Shadow, v.DefaultMissed)
	}
	if b.Len() == 0 {
		return "流量索引里没有任何带判定的行"
	}
	return "流量索引里的判定：\n" + b.String()
}
