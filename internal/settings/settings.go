// Package settings is the instance-level model configuration.
//
// The console resolves the active profile and flat overrides from the
// harness's cyber.yaml. Effective applies environment fallbacks, and
// RuntimeConfig renders the resolved connection as flat llm fields for the
// local harness. The operator's saved provider catalogue remains in cyber.yaml.
//
// settings.json is kept as the pre-harness location: it is read when the harness
// file has no profile (an upgrade) and written alongside every save so an older
// binary pointed at the same data directory still starts configured.
package settings

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/scope"
)

// MaxAuxiliaryConcurrency is the upper bound of the operator-tunable gate that
// serialises review and report runs (one auxiliary model call at a time by
// default). It is a console setting, not a harness setting.
const MaxAuxiliaryConcurrency = 8

// Model is the shared LLM configuration.
type Model struct {
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key"`
	Model         string `json:"model"`
	Provider      string `json:"provider,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
}

// Runtime groups the instance-level knobs that belong to the live console
// rather than to a project or to a harness profile. The review/report gate is
// process-wide and shared by every project, so it is not a project setting.
//
// It persists in the legacy settings.json only: the harness file (cyber.yaml)
// is the harness's own model configuration and must not gain these fields.
type Runtime struct {
	AuxiliaryConcurrency int `json:"auxiliary_concurrency,omitempty"`
	// MaxRuns / MaxWorkers are the operator-tuned instance defaults for intent
	// concurrency. A nil pointer means "inherit the startup flag"
	// (--max-runs / --max-workers); a value (0 included) is the live override.
	// They sit beside the auxiliary gate because they are console runtime state,
	// not a project manifest field. Read at dispatch time, so a save takes
	// effect without a restart.
	MaxRuns    *int `json:"max_runs,omitempty"`
	MaxWorkers *int `json:"max_workers,omitempty"`
}

// Validate rejects values the gate cannot honour.
func (r Runtime) Validate() error {
	if r.AuxiliaryConcurrency < 1 || r.AuxiliaryConcurrency > MaxAuxiliaryConcurrency {
		return fmt.Errorf("auxiliary_concurrency 必须在 1..%d 之间", MaxAuxiliaryConcurrency)
	}
	if r.MaxRuns != nil && *r.MaxRuns < 0 {
		return fmt.Errorf("max_runs 不能是负数（0 = 不限）")
	}
	if r.MaxWorkers != nil && *r.MaxWorkers < 0 {
		return fmt.Errorf("max_workers 不能是负数（0 = 不限）")
	}
	return nil
}

// File is what lands on disk.
type File struct {
	Model   Model   `json:"model"`
	Runtime Runtime `json:"runtime,omitempty"`
	// Route is the operator's multi-account chain. It never reaches the
	// harness file directly: the current key is projected into Model and
	// mirrors through the existing Save path. nil = no route; every behaviour
	// is exactly as before.
	Route *Route `json:"route,omitempty"`
	// RuleSource is the GitHub rule source the console syncs the rule library
	// from (docs/rules.md). It is the console's own section: the harness never
	// sees it. nil = the defaults in rules_source.go.
	RuleSource *RuleSource `json:"rule_source,omitempty"`
	// KBSource is the GitHub knowledge source the console syncs world knowledge
	// from (docs/kb.md). Console-owned like RuleSource; nil = the defaults in
	// kb_source.go.
	KBSource *KBSource `json:"kb_source,omitempty"`
	// OtelEnv is the OTLP export environment injected into the host child
	// Console-owned like Runtime: the harness
	// file never sees it. nil on a save keeps the stored pairs.
	OtelEnv map[string]string `json:"otel_env,omitempty"`
	// Fence is the instance red lines (internal/scope): the command/domain
	// lists that ride every turn as the node's GlobalFence extension. The
	// console's own section like RuleSource. nil = unconfigured, no extension.
	Fence *scope.FenceConfig `json:"fence,omitempty"`
	// SideQuestion is the per-session side-question quota (docs/04
	// 「旁路提问」). The console's own section; nil = the factory default.
	SideQuestion *SideQuestionSettings `json:"side_question,omitempty"`
}

// Store owns the harness model configuration and the instance settings.json
// file, which also provides the model fallback for older installations.
type Store struct {
	mu   sync.RWMutex
	path string // legacy settings.json
	// writeMu serialises writes to cyber.yaml and settings.json, including
	// reads used to prepare those writes.
	writeMu sync.Mutex
	// harness is the file the console actually edits (<home>/.cyber/cyber.yaml).
	// Empty means the account has no home directory; only the legacy file is
	// usable then.
	harness string
	f       File

	profile string
	lastErr error
}

// Load reads the harness profile; a missing file is an empty configuration, not
// an error. settings.json is the fallback for a data directory configured before
// the console read the harness file.
func Load(path string) (*Store, error) {
	return LoadAt(path, HarnessConfigPath())
}

// LoadAt is Load with an explicit harness path (tests, deployments where the
// control plane runs as a different account).
func LoadAt(path, harness string) (*Store, error) {
	s := &Store{path: path, harness: harness}
	b, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(b, &s.f); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	case os.IsNotExist(err):
	default:
		return nil, err
	}
	return s, nil
}

// Path is the file the console edits: the harness profile when there is one.
func (s *Store) Path() string {
	if s.harness != "" {
		return s.harness
	}
	return s.path
}

// LegacyPath is the pre-harness settings.json, kept for the console's migration
// note and for an operator who needs the old file.
func (s *Store) LegacyPath() string { return s.path }

// Get returns a copy of the legacy file.
func (s *Store) Get() File {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.f
}

// RuntimeSettings is the effective instance runtime configuration. An absent or
// non-positive value reads as the default of 1 (one auxiliary model call at a
// time, the historic behaviour), and a value above the maximum is clamped to
// MaxAuxiliaryConcurrency instead of being rejected, so a hand-edited file
// cannot take the console down.
func (s *Store) RuntimeSettings() Runtime {
	s.mu.RLock()
	rt := s.f.Runtime
	s.mu.RUnlock()
	if rt.AuxiliaryConcurrency <= 0 {
		rt.AuxiliaryConcurrency = 1
	}
	if rt.AuxiliaryConcurrency > MaxAuxiliaryConcurrency {
		rt.AuxiliaryConcurrency = MaxAuxiliaryConcurrency
	}
	// A hand-edited negative is treated as "inherit the startup flag" rather
	// than a cap that can never be met.
	if rt.MaxRuns != nil && *rt.MaxRuns < 0 {
		rt.MaxRuns = nil
	}
	if rt.MaxWorkers != nil && *rt.MaxWorkers < 0 {
		rt.MaxWorkers = nil
	}
	return rt
}

// SetRuntime validates and persists the instance runtime knobs to the legacy
// settings.json, preserving the model block. The harness file is deliberately
// not touched: it is the model configuration, not the console's runtime state.
// writeMu is shared with Save because both rewrite the same legacy file.
func (s *Store) SetRuntime(rt Runtime) error {
	if err := rt.Validate(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.Runtime = rt
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.mu.Unlock()
	return nil
}

// harnessModel reads the active profile, then falls back to the legacy file and
// the process environment. Reading on every call is deliberate: the harness's
// own web UI writes the same file, and the console must show that edit without a
// restart.
func (s *Store) harnessModel() Model {
	if s.harness == "" {
		return s.Get().Model
	}
	m, profile, err := readHarnessModel(s.harness)
	s.mu.Lock()
	s.lastErr = err
	if err == nil {
		s.profile = profile
	}
	legacy := s.f.Model
	s.mu.Unlock()
	if err != nil {
		// A malformed file must not take the console down: the last good value
		// (usually CYBER_* in the environment, or settings.json) keeps working
		// and View() reports the parse error.
		return legacy
	}
	if !m.any() {
		return legacy
	}
	return m
}

// Effective is the configuration a decider and a local run actually use.
func (s *Store) Effective() Model {
	return withEnv(s.harnessModel())
}

// withEnv fills the blanks from the process environment: a deployment that
// never opened the settings page keeps working, exactly like the harness.
func withEnv(m Model) Model {
	if m.BaseURL == "" {
		m.BaseURL = strings.TrimSpace(os.Getenv("CYBER_BASE_URL"))
	}
	if m.APIKey == "" {
		m.APIKey = strings.TrimSpace(os.Getenv("CYBER_API_KEY"))
	}
	if m.Model == "" {
		m.Model = strings.TrimSpace(os.Getenv("CYBER_MODEL"))
	}
	if m.Provider == "" {
		m.Provider = strings.TrimSpace(os.Getenv("CYBER_PROVIDER"))
	}
	if m.ContextWindow <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CYBER_CONTEXT_WINDOW"))); err == nil {
			m.ContextWindow = n
		}
	}
	if m.MaxTokens <= 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CYBER_MAX_TOKENS"))); err == nil {
			m.MaxTokens = n
		}
	}
	// No default here on purpose: 0 means "not set", Args() omits --max-tokens
	// and the decider omits max_tokens, so both sides use the harness/provider
	// default. An invented cap is how the two consumers drifted apart.
	m.BaseURL = modelclient.NormalizeOpenCodeBase(m.BaseURL)
	return m
}

// any reports whether the file said anything about the model at all.
func (m Model) any() bool {
	return m.BaseURL != "" || m.APIKey != "" || m.Model != "" || m.Provider != "" ||
		m.ContextWindow > 0 || m.MaxTokens > 0
}

// Route returns the stored multi-account chain, if any.
func (s *Store) Route() (Route, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.Route == nil {
		return Route{}, false
	}
	return *s.f.Route, true
}

// RouteManaged reports whether the console's model half is governed by a
// multi-account route: two or more usable keys on the chain. With one usable
// key the settings form keeps editing it directly, so the legacy behaviour
// stays intact for single-account deployments.
func (s *Store) RouteManaged() bool {
	r, ok := s.Route()
	if !ok {
		return false
	}
	return len(r.UsableKeyIDs()) >= 2
}

// SetRoute validates and persists the account chain to settings.json (never
// the harness file). Secrets merge by key id: an empty APIKey on a known key
// keeps the stored secret, so the console never has to echo it. On the very
// first save the chain's first key may omit its secret and inherits the
// currently effective one — that is how the existing connection joins the
// route. No adoption happens afterwards: a brand-new key must carry a secret.
func (s *Store) SetRoute(in Route) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.RLock()
	stored := s.f.Route
	s.mu.RUnlock()

	if stored == nil && len(in.Keys) > 0 {
		// Adoption: only on the first save, only for the first key of the
		// chain. The source is the effective connection (harness file + env),
		// not the legacy mirror: a deployment that only ever configured
		// cyber.yaml has an empty File.Model here.
		first := &in.Keys[0]
		if strings.TrimSpace(first.APIKey) == "" {
			first.APIKey = strings.TrimSpace(s.Effective().APIKey)
		}
	} else if stored != nil {
		// Merge write-only secrets by key id.
		for i := range in.Keys {
			if strings.TrimSpace(in.Keys[i].APIKey) != "" {
				continue
			}
			for j := range stored.Keys {
				if stored.Keys[j].ID == in.Keys[i].ID {
					in.Keys[i].APIKey = stored.Keys[j].APIKey
					break
				}
			}
		}
	}

	if err := in.Validate(); err != nil {
		return err
	}

	s.mu.RLock()
	f := s.f
	s.mu.RUnlock()
	f.Route = &in
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.mu.Unlock()
	return nil
}

// Save writes the harness profile atomically with owner-only permissions (it
// holds an API key), then mirrors the legacy settings.json so an older binary on
// the same data directory still starts configured.
func (s *Store) Save(f File) error {
	f.Model.BaseURL = modelclient.NormalizeOpenCodeBase(f.Model.BaseURL)
	if err := f.Model.Validate(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	// A caller that only edits the model (the usual console save) passes no
	// Runtime: keep the stored one instead of wiping the operator's setting.
	if f.Runtime.AuxiliaryConcurrency == 0 {
		s.mu.RLock()
		f.Runtime = s.f.Runtime
		s.mu.RUnlock()
	}
	// Same rule for the OTLP export environment: a save that carries no
	// otel_env keeps the stored pairs instead of silently unexporting spans.
	if f.OtelEnv == nil {
		s.mu.RLock()
		f.OtelEnv = s.f.OtelEnv
		s.mu.RUnlock()
	}
	// A model save mirrors the current key into the harness file, and it must
	// not wipe the chain.
	if f.Route == nil {
		s.mu.RLock()
		f.Route = s.f.Route
		s.mu.RUnlock()
	}
	// The fence section is console state the model save never edits: a save
	// that carries none keeps the stored red lines instead of unfencing the
	// instance.
	if f.Fence == nil {
		s.mu.RLock()
		f.Fence = s.f.Fence
		s.mu.RUnlock()
	}
	// The knowledge source is console state the model save never edits: a save
	// that carries none keeps the stored source instead of unfencing the sync.
	if f.KBSource == nil {
		s.mu.RLock()
		f.KBSource = s.f.KBSource
		s.mu.RUnlock()
	}
	if s.harness != "" {
		if err := writeHarnessModel(s.harness, f.Model); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.mu.Lock()
	s.f = f
	s.lastErr = nil
	s.mu.Unlock()
	return nil
}

// Profile is the harness profile id the console edited; empty before the first
// read or when the file has no profile.
func (s *Store) Profile() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.profile
}

// HarnessError is the last read error (a malformed cyber.yaml). It is surfaced
// instead of silently pretending the file was empty.
func (s *Store) HarnessError() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastErr
}

// Configured says whether a decider can be built from this configuration.
func (m Model) Configured() bool {
	return strings.TrimSpace(m.BaseURL) != "" &&
		strings.TrimSpace(m.APIKey) != "" &&
		strings.TrimSpace(m.Model) != ""
}

// Validate rejects shapes the harness would reject anyway, before they are
// written down.
func (m Model) Validate() error {
	if m.BaseURL != "" {
		u, err := url.Parse(m.BaseURL)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return fmt.Errorf("base_url 不是合法地址：%q", m.BaseURL)
		}
	}
	if m.ContextWindow < 0 || m.MaxTokens < 0 {
		return fmt.Errorf("context_window / max_tokens 不能为负")
	}
	return nil
}

// Env is the harness's own environment contract (CYBER_*).
func (m Model) Env() []string {
	var out []string
	add := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, k+"="+v)
		}
	}
	add("CYBER_BASE_URL", m.BaseURL)
	add("CYBER_API_KEY", m.APIKey)
	add("CYBER_MODEL", m.Model)
	add("CYBER_PROVIDER", m.Provider)
	return out
}

// Args are the harness flags the console exposes. They are appended to every
// local run; an AOP node keeps its host-side configuration (docs/14).
func (m Model) Args() []string {
	var out []string
	if m.ContextWindow > 0 {
		out = append(out, "--context-window", strconv.Itoa(m.ContextWindow))
	}
	if m.MaxTokens > 0 {
		out = append(out, "--max-tokens", strconv.Itoa(m.MaxTokens))
	}
	return out
}

// View is the API shape: the key is never echoed back, only whether one is set.
// A PUT may carry api_key; leaving it empty keeps the stored key.
//
// Path is the harness profile the console edits, Profile its llm.active_profile,
// and HarnessError names a file that exists but cannot be parsed (in which case
// the form still shows the effective fallback values).
//
// McpServers / SearchHasKey are the product sections the local scan reads from
// the flat top-level sections (mcp.mcpServers, search.tavily_keys). On read they are masked; on a
// PUT, McpServers=nil keeps the stored servers, an empty map removes them,
// search_tavily_key=="" keeps the stored key and clear_search_key removes it.
//
// Applied / RequiresRestart / RestartReason are response-only: they tell the
// console whether a save reached the running host without a restart ("online"),
// needed one, or could not be hot-applied because a product section changed.
type View struct {
	BaseURL       string `json:"base_url"`
	APIKey        string `json:"api_key,omitempty"`
	APIKeySet     bool   `json:"api_key_set"`
	Model         string `json:"model"`
	Provider      string `json:"provider,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	Configured    bool   `json:"configured"`
	Path          string `json:"path"`
	LegacyPath    string `json:"legacy_path,omitempty"`
	Profile       string `json:"active_profile,omitempty"`
	HarnessError  string `json:"harness_error,omitempty"`

	McpServers     map[string]MCPServer `json:"mcp_servers,omitempty"`
	SearchHasKey   bool                 `json:"search_has_key"`
	SearchKeyCount int                  `json:"search_key_count,omitempty"`
	ProductError   string               `json:"product_error,omitempty"`

	Guardrail         GuardrailPolicyView `json:"guardrail"`
	GuardrailEditable bool                `json:"guardrail_editable"`
	Gateway           GatewayView         `json:"gateway"`

	// Recon is the passive-reconnaissance credential summary (cyber.yaml
	// top-level recon): whether the hunter/tavily keys are set, plus the
	// source proxy (userinfo masked) and per-query limit. ReconError names a
	// stored section the engine's own declaration graph rejects — the card
	// reports it instead of pretending the sources are unconfigured.
	Recon      ReconView `json:"recon"`
	ReconError string    `json:"recon_error,omitempty"`
	// ReconWrite is the write-only credential input. nil leaves the stored
	// section alone. It never echoes back — Recon above is the source of truth
	// after a save.
	ReconWrite *ReconInput `json:"recon_write,omitempty"`

	// RouteManaged says the model half is governed by a multi-account route:
	// the settings form shows a read-only projection and PUTs carrying model
	// fields are rejected (the route API owns them).
	RouteManaged bool `json:"route_managed,omitempty"`

	// TrafficBodyRetentionBytes is the explicit scan capture-directory retention
	// override in bytes, or 0 when the operator has not set one. GET reports 0 for
	// "default applies" (the console renders that as 默认, never as a 0 byte
	// budget); on a PUT, nil means "leave the stored value alone" and an explicit
	// 0 removes the override. EffectiveBytes is what the scan will actually use
	// (the explicit value, else the default), so API consumers need not duplicate
	// the defaulting rule. The remaining fields are read-only metadata for the
	// console form: default, allowed range, whether an operator value exists and
	// where the effective value came from.
	TrafficBodyRetentionBytes          *int64 `json:"traffic_body_retention_bytes,omitempty"`
	TrafficBodyRetentionEffectiveBytes int64  `json:"traffic_body_retention_effective_bytes"`
	TrafficBodyRetentionDefault        int64  `json:"traffic_body_retention_default"`
	TrafficBodyRetentionMin            int64  `json:"traffic_body_retention_min_bytes"`
	TrafficBodyRetentionMax            int64  `json:"traffic_body_retention_max_bytes"`
	TrafficBodyRetentionExplicit       bool   `json:"traffic_body_retention_explicit"`
	TrafficBodyRetentionSource         string `json:"traffic_body_retention_source,omitempty"`

	// OtelEnv is the stored OTLP export environment (OTEL_* key/values) that the
	// host child inherits. The values are endpoints and service names, not
	// credentials, so they are echoed as-is; a save carrying the key replaces
	// the whole map. Applied at host start: a changed save reports the restart.
	OtelEnv map[string]string `json:"otel_env,omitempty"`

	// OptionalTools is the enabled harness tool groups (agent.tools). Empty or
	// absent is the harness default: every group enabled. The registry travels
	// with the view so the console renders checkboxes without owning the list.
	OptionalTools    []string           `json:"optional_tools,omitempty"`
	OptionalToolsAll []OptionalToolInfo `json:"optional_tools_all,omitempty"`

	// Write-only inputs. They are never persisted or echoed.
	SearchTavilyKey string `json:"search_tavily_key,omitempty"`
	ClearSearchKey  bool   `json:"clear_search_key,omitempty"`

	// Save outcome, response-only.
	Applied         string `json:"applied,omitempty"`
	RequiresRestart bool   `json:"requires_restart,omitempty"`
	RestartReason   string `json:"restart_reason,omitempty"`
}

// ViewOf masks the secret.
func ViewOf(m Model, path string) View {
	return View{
		BaseURL:       m.BaseURL,
		APIKeySet:     strings.TrimSpace(m.APIKey) != "",
		Model:         m.Model,
		Provider:      m.Provider,
		ContextWindow: m.ContextWindow,
		MaxTokens:     m.MaxTokens,
		Configured:    m.Configured(),
		Path:          path,
	}
}

// View is the console's read of the store, including where the values live.
func (s *Store) View() View {
	v := ViewOf(s.Effective(), s.Path())
	v.LegacyPath = s.LegacyPath()
	v.Profile = s.Profile()
	if err := s.HarnessError(); err != nil {
		v.HarnessError = err.Error()
	}
	if product, err := s.ProductView(); err != nil {
		v.ProductError = err.Error()
	} else {
		v.McpServers = product.MCPServers
		v.SearchHasKey = product.SearchKeySet
		v.SearchKeyCount = product.SearchKeyCount
	}
	v.RouteManaged = s.RouteManaged()
	v.Guardrail = s.GuardrailPolicy()
	v.GuardrailEditable = s.harness != "" && v.HarnessError == ""
	v.Gateway = s.gatewayView()
	if recon, err := s.Recon(); err != nil {
		v.ReconError = err.Error()
	} else {
		v.Recon = recon
	}
	retention := s.TrafficRetention()
	// The wire value is the explicit override or 0: GET must not make the
	// generated default look like an operator-set number.
	explicitBytes := int64(0)
	if retention.Explicit {
		explicitBytes = retention.Bytes
	}
	v.TrafficBodyRetentionBytes = &explicitBytes
	v.TrafficBodyRetentionEffectiveBytes = retention.Bytes
	v.TrafficBodyRetentionDefault = retention.Default
	v.TrafficBodyRetentionMin = retention.Min
	v.TrafficBodyRetentionMax = retention.Max
	v.TrafficBodyRetentionExplicit = retention.Explicit
	v.TrafficBodyRetentionSource = retention.Source
	if env := s.OtelEnv(); len(env) > 0 {
		v.OtelEnv = env
	}
	if tools := s.OptionalTools(); len(tools) > 0 {
		v.OptionalTools = tools
	}
	v.OptionalToolsAll = OptionalToolsRegistry
	return v
}

// ApplyView merges a console update into the current model. An empty api_key
// means "keep the one already stored", so the UI never has to echo the secret.
func ApplyView(cur Model, in View) Model {
	return ApplyViewPerField(cur, in, ModelFields{BaseURL: true, APIKey: true, Model: true, Provider: true, ContextWindow: true, MaxTokens: true})
}

// ApplyViewPerField applies only the model fields the request carried
// (ModelFields from ModelFieldsIn); fields not carried keep the current
// effective values. api_key is special: even a carried empty value preserves
// the stored key (a save that clears the key would break the connection).
func ApplyViewPerField(cur Model, in View, carried ModelFields) Model {
	out := cur
	if carried.BaseURL {
		out.BaseURL = strings.TrimSpace(in.BaseURL)
	}
	if carried.Model {
		out.Model = strings.TrimSpace(in.Model)
	}
	if carried.Provider {
		out.Provider = strings.TrimSpace(in.Provider)
	}
	if carried.ContextWindow {
		out.ContextWindow = in.ContextWindow
	}
	if carried.MaxTokens {
		out.MaxTokens = in.MaxTokens
	}
	if k := strings.TrimSpace(in.APIKey); k != "" {
		out.APIKey = k
	} else if !carried.APIKey {
		out.APIKey = cur.APIKey
	}
	return out
}

// ModelFields reports which model fields a raw PUT body carried. The route
// guard needs it because a route-managed save must not touch the model half:
// with a multi-account chain in charge, a model-field save here cannot say
// which key it means.
type ModelFields struct {
	BaseURL, APIKey, Model, Provider, ContextWindow, MaxTokens bool
}

func (f ModelFields) Any() bool {
	return f.BaseURL || f.APIKey || f.Model || f.Provider || f.ContextWindow || f.MaxTokens
}

// ModelFieldsIn reads the model-field keys out of a raw PUT body. A JSON null
// for one of them is rejected: it reads like a save and would silently clear
// a field the operator never saw.
func ModelFieldsIn(body []byte) (ModelFields, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return ModelFields{}, err
	}
	out := ModelFields{}
	for name, carried := range map[string]*bool{
		"base_url": &out.BaseURL, "api_key": &out.APIKey, "model": &out.Model, "provider": &out.Provider,
		"context_window": &out.ContextWindow, "max_tokens": &out.MaxTokens,
	} {
		value, ok := raw[name]
		if !ok {
			continue
		}
		if strings.TrimSpace(string(value)) == "null" {
			return ModelFields{}, fmt.Errorf("模型字段不能为 null（%s）", name)
		}
		*carried = true
	}
	return out, nil
}
