package settings

// The passive-reconnaissance credentials (`recon` in the node document, one of
// the roots the engine's declaration graph accepts). The section rides the
// shared document: the Hub codec declares it, a save pushes it through
// UpdateConfig, and the scan rebuilds its profile from the pushed snapshot, so
// the next passive call reads a new key without a process restart. "Is it
// configured" is observable in the node's startup line and the doctor
// self-check, not in any command menu.
//
// The API is the operator surface and never echoes a key: the view carries
// presence only, and the write input is write-only. A save that sends a masked
// proxy userinfo keeps the stored credentials (the model-connection proxy's
// round-trip). The engine's own declaration graph validates every save — the
// shell adds no key list of its own. The card carries one key field per
// credential-bearing source; the per-source extras the engine accepts on the
// same instances (base_url, fofa's own proxy and limit) stay file-only, and a
// stored fofa proxy is a declared secret, so it rides the redaction list
// regardless.

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"

	passiveconfig "github.com/chainreactors/cyber/exts/passive/config"
	"github.com/chainreactors/cyber/pkg/assembly"
	cfg "github.com/chainreactors/cyber/pkg/config"
	"gopkg.in/yaml.v3"
)

// ReconSourceView is one credential-bearing passive source the engine
// declares: presence only, never the key itself.
type ReconSourceView struct {
	Name   string `json:"name"`
	KeySet bool   `json:"key_set"`
}

// ReconSourceInput is one source's write input. An empty key keeps the stored
// one; Clear removes it. Other fields of the same gateway instance (a
// hand-written base_url, enabled) are never touched.
type ReconSourceInput struct {
	Key   string `json:"key,omitempty"`
	Clear bool   `json:"clear,omitempty"`
}

// ReconView is the console's read: whether each key is set, plus the proxy and
// limit as written (the proxy with its userinfo masked). The keys themselves
// are structurally absent — nothing here can echo them. Sources is the
// engine-declared source list (excluding hunter, whose single field above
// owns that credential) with per-source presence.
type ReconView struct {
	HunterKeySet bool              `json:"hunter_key_set"`
	TavilyKeySet bool              `json:"tavily_key_set"`
	Proxy        string            `json:"proxy,omitempty"`
	Limit        *int              `json:"limit,omitempty"`
	Sources      []ReconSourceView `json:"sources"`
	// Source is the one-sentence status the card shows.
	Source string `json:"source,omitempty"`
}

// ReconInput is one card save. An empty key keeps the stored one; Clear*
// removes it. Proxy and Limit are pointers: nil keeps the stored value, an
// empty proxy removes it (direct egress for the recon sources), ClearLimit
// removes the stored limit. Sources carries the other passive sources; each
// is written to its engine-declared gateway instance.
type ReconInput struct {
	HunterAPIKey   string                      `json:"hunter_api_key,omitempty"`
	ClearHunterKey bool                        `json:"clear_hunter_key,omitempty"`
	TavilyKey      string                      `json:"tavily_key,omitempty"`
	ClearTavilyKey bool                        `json:"clear_tavily_key,omitempty"`
	Proxy          *string                     `json:"proxy,omitempty"`
	Limit          *int                        `json:"limit,omitempty"`
	ClearLimit     bool                        `json:"clear_limit,omitempty"`
	Sources        map[string]ReconSourceInput `json:"sources,omitempty"`
}

// reconValues is the merged section as it would be stored: real values, an
// empty string being the engine's spelling of "absent".
type reconValues struct {
	HunterAPIKey string
	TavilyKey    string
	Proxy        string
	Limit        *int
}

func (v reconValues) view() ReconView {
	out := ReconView{
		HunterKeySet: strings.TrimSpace(v.HunterAPIKey) != "",
		TavilyKeySet: strings.TrimSpace(v.TavilyKey) != "",
		Proxy:        MaskProxyCredentials(v.Proxy),
	}
	if v.Limit != nil {
		limit := *v.Limit
		out.Limit = &limit
	}
	return out
}

func (v reconValues) empty() bool {
	return strings.TrimSpace(v.HunterAPIKey) == "" && strings.TrimSpace(v.TavilyKey) == "" &&
		strings.TrimSpace(v.Proxy) == "" && v.Limit == nil
}

// reconStatus is the card's one-sentence read. The passive sources named here
// are the same fact the node's startup line reports (`uncover <来源>` vs
// `skip uncover passive unavailable`) — presence is the engine's availability
// rule, with the recon hunter spelling folded in at the source.
func reconStatus(view ReconView, presence map[string]bool) string {
	parts := make([]string, 0, len(presence)+3)
	for _, name := range sortedNames(presence) {
		if presence[name] {
			parts = append(parts, name)
		}
	}
	if view.TavilyKeySet {
		parts = append(parts, "tavily")
	}
	if view.Proxy != "" {
		parts = append(parts, "代理")
	}
	if view.Limit != nil {
		parts = append(parts, fmt.Sprintf("限额 %d", *view.Limit))
	}
	if len(parts) == 0 {
		return "未配置：填入至少一个来源的密钥后，passive 测绘才可用"
	}
	return "已配置：" + strings.Join(parts, "、")
}

func sortedNames(presence map[string]bool) []string {
	names := make([]string, 0, len(presence))
	for name := range presence {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// storedRecon decodes the stored section with the engine's declaration graph.
// The declaration graph is the only accepted-shape list: a section holding
// keys the current engine no longer takes fails here with the engine's words,
// not as an unconfigured card.
func storedRecon(doc *yaml.Node) (reconValues, error) {
	section, err := productMapping(doc, "recon")
	if err != nil {
		return reconValues{}, err
	}
	if section == nil {
		return reconValues{}, nil
	}
	data, err := yaml.Marshal(section)
	if err != nil {
		return reconValues{}, fmt.Errorf("编码 recon 段失败：%w", err)
	}
	var fields map[string]any
	if err := yaml.Unmarshal(data, &fields); err != nil {
		return reconValues{}, fmt.Errorf("解析 recon 段失败：%w", err)
	}
	decoded, err := assembly.DocumentSections().Decode("recon", fields)
	if err != nil {
		return reconValues{}, err
	}
	recon := decoded.(*passiveconfig.Recon)
	return reconValues{HunterAPIKey: recon.HunterAPIKey, TavilyKey: recon.TavilyKey, Proxy: recon.Proxy, Limit: recon.Limit}, nil
}

// reconSourceKind is one engine-declared passive source.
type reconSourceKind struct {
	keyless bool // needs no key; an enabled instance alone makes it available
}

// reconKindInfo maps the engine's per-source sections, hunter included: the
// list comes from the engine at runtime — the shell keeps no list of its
// own. The keyless test names fofa the same way the engine's own gateway
// binding does: fofa's schema requires a key but has no env credential name
// (the binding's `if name == "fofa"` case), while shodan-idb declares no key
// at all.
func reconKindInfo() map[string]reconSourceKind {
	out := make(map[string]reconSourceKind, len(passiveconfig.Sections()))
	for _, section := range passiveconfig.Sections() {
		name := section.Key
		out[name] = reconSourceKind{keyless: name != "fofa" && passiveconfig.Credential(name) == ""}
	}
	return out
}

// reconSourceKinds lists the card-managed sources in stable order. hunter is
// absent on purpose: recon.hunter_api_key and gateway.hunter.key feed the
// same engine credential (the passive binding's hunter case), and the card
// keeps one place to fill it — the recon field. Keyless sources are absent
// because a key field for them could only ever be rejected by the engine
// ("does not use an API key"); enabling one is a gateway entry in the file,
// and the status still counts it once enabled.
func reconSourceKinds() []string {
	kinds := reconKindInfo()
	names := make([]string, 0, len(kinds))
	for name, info := range kinds {
		if name == "hunter" || info.keyless {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// gatewayInstances renders the stored gateway section as name → fields. A
// missing section is an empty mapping; an entry we cannot read as a mapping
// is the operator's text — reported, never rewritten away.
func gatewayInstances(doc *yaml.Node) (map[string]map[string]any, error) {
	section, err := productMapping(doc, "gateway")
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]any{}
	if section == nil {
		return out, nil
	}
	data, err := yaml.Marshal(section)
	if err != nil {
		return nil, fmt.Errorf("编码 gateway 段失败：%w", err)
	}
	var fields map[string]any
	if err := yaml.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("解析 gateway 段失败：%w", err)
	}
	for name, raw := range fields {
		entry, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("cyber.yaml 的 gateway.%s 必须是映射", name)
		}
		out[name] = entry
	}
	return out, nil
}

func instanceKind(name string, entry map[string]any) string {
	if kind, ok := entry["kind"].(string); ok && kind != "" {
		return kind
	}
	return name
}

func reconInstanceEnabled(entry map[string]any) bool {
	enabled, ok := entry["enabled"].(bool)
	return !ok || enabled
}

func instanceKey(entry map[string]any) string {
	value, _ := entry["key"].(string)
	return strings.TrimSpace(value)
}

// sourcePresence is the engine's own availability rule projected onto the
// document — the fact the node's startup line reports. A keyed source is
// available when an enabled instance carries a key; a keyless source, when
// an instance is enabled at all. An explicitly disabled instance takes the
// kind out of the engine's Sources() even when another spelling (the recon
// hunter key) carries a credential, so a disabled kind wins last, whatever
// else the section holds. The hunter spelling from the recon section is
// folded in by the caller.
func sourcePresence(instances map[string]map[string]any, hunterKeySet bool) map[string]bool {
	kinds := reconKindInfo()
	presence := map[string]bool{}
	if hunterKeySet {
		presence["hunter"] = true
	}
	disabled := map[string]bool{}
	for name, entry := range instances {
		kind := instanceKind(name, entry)
		if _, known := kinds[kind]; !known {
			continue
		}
		if !reconInstanceEnabled(entry) {
			disabled[kind] = true
			continue
		}
		if kinds[kind].keyless || instanceKey(entry) != "" {
			presence[kind] = true
		}
	}
	for kind := range disabled {
		presence[kind] = false
	}
	return presence
}

// mergeReconSources folds the source inputs over the stored gateway
// instances: the mapping a save would store. A cleared instance loses only
// its key; one left empty is removed whole. Untouched entries (the clash
// subscription among them) pass through unchanged.
func mergeReconSources(stored map[string]map[string]any, in map[string]ReconSourceInput) map[string]map[string]any {
	merged := make(map[string]map[string]any, len(stored))
	for name, entry := range stored {
		merged[name] = cloneFields(entry)
	}
	for name, input := range in {
		entry := merged[name]
		if entry == nil {
			entry = map[string]any{}
		}
		if input.Clear {
			delete(entry, "key")
			if len(entry) == 0 {
				delete(merged, name)
				continue
			}
			merged[name] = entry
			continue
		}
		if key := strings.TrimSpace(input.Key); key != "" {
			entry["key"] = key
			merged[name] = entry
		}
	}
	return merged
}

func cloneFields(entry map[string]any) map[string]any {
	out := make(map[string]any, len(entry))
	for key, value := range entry {
		out[key] = value
	}
	return out
}

// reconSourceSchemas is the engine's per-source schema registry, the same
// list gateway.Declare installs for instance validation.
var reconSourceSchemas = sync.OnceValue(func() *cfg.Sections {
	registry := cfg.NewSections()
	if _, err := registry.Add(passiveconfig.Sections()...); err != nil {
		panic(err) // the engine's own list must add cleanly; it does for the node
	}
	registry.Seal()
	return registry
})

// validateReconSources decodes the instances a save touches with the engine's
// own per-source rules, so a rejected save reports the engine's words before
// anything is persisted.
func validateReconSources(instances map[string]map[string]any, in ReconInput) error {
	for name := range in.Sources {
		entry, ok := instances[name]
		if !ok {
			continue // cleared away whole
		}
		fields := make(map[string]any, len(entry))
		for key, value := range entry {
			if key == "kind" || key == "enabled" {
				continue
			}
			fields[key] = value
		}
		if _, err := reconSourceSchemas().Decode(name, fields); err != nil {
			return fmt.Errorf("gateway.%s：%w", name, err)
		}
	}
	return nil
}

// reconMerge folds an input over the stored sections: the recon values and
// the gateway instances a save would store. The proxy's masked userinfo keeps
// the stored credentials; a mask with nothing stored behind it is an error,
// not a silent strip.
func (s *Store) reconMerge(in ReconInput) (reconValues, map[string]map[string]any, error) {
	// Keys are credentials, not prose: shape is the only local check (same
	// rule as the search key) — the engine's decode owns everything else. It
	// runs here so both the validate phase and the save phase refuse before
	// anything is persisted.
	for _, key := range []string{in.HunterAPIKey, in.TavilyKey} {
		if strings.ContainsAny(key, "\r\n\x00") {
			return reconValues{}, nil, fmt.Errorf("测绘密钥不能包含换行或 NUL")
		}
	}
	known := reconKindInfo()
	for name, source := range in.Sources {
		if name == "hunter" {
			return reconValues{}, nil, fmt.Errorf("hunter 的密钥由 hunter_api_key 一栏保存，不在 sources 里重复")
		}
		if _, ok := known[name]; !ok {
			return reconValues{}, nil, fmt.Errorf("%s 不是引擎声明的测绘来源", name)
		}
		key := strings.TrimSpace(source.Key)
		if strings.ContainsAny(key, "\r\n\x00") {
			return reconValues{}, nil, fmt.Errorf("%s 的密钥不能包含换行或 NUL", name)
		}
		// A save that both sets and clears the same key is ambiguous; the jev
		// card rejects the pair the same way. Silently picking one side would
		// hide what the console meant.
		if source.Clear && key != "" {
			return reconValues{}, nil, fmt.Errorf("%s：clear 与 key 不能同时给出", name)
		}
	}
	if in.ClearHunterKey && strings.TrimSpace(in.HunterAPIKey) != "" {
		return reconValues{}, nil, fmt.Errorf("clear_hunter_key 与 hunter_api_key 不能同时给出")
	}
	if in.ClearTavilyKey && strings.TrimSpace(in.TavilyKey) != "" {
		return reconValues{}, nil, fmt.Errorf("clear_tavily_key 与 tavily_key 不能同时给出")
	}
	if in.ClearLimit && in.Limit != nil {
		return reconValues{}, nil, fmt.Errorf("clear_limit 与 limit 不能同时给出")
	}
	_, doc, err := s.readDocument()
	if err != nil {
		return reconValues{}, nil, err
	}
	stored, err := storedRecon(doc)
	if err != nil {
		return reconValues{}, nil, fmt.Errorf("recon 段当前无法解析：%w", err)
	}
	instances, err := gatewayInstances(doc)
	if err != nil {
		return reconValues{}, nil, fmt.Errorf("gateway 段当前无法解析：%w", err)
	}
	// The card manages exactly one instance per kind, the one named after it.
	// A hand-written alias (`alt-shodan: {kind: shodan}`) is the engine's own
	// spelling, but letting the card add the canonical instance beside it
	// would leave the node two instances to choose from at startup. The save
	// names the collision instead of creating it.
	for name, source := range in.Sources {
		if strings.TrimSpace(source.Key) == "" || name == "" {
			continue
		}
		for instance := range instances {
			if instance != name && instanceKind(instance, instances[instance]) == name {
				return reconValues{}, nil, fmt.Errorf("gateway 里已有 %s 的实例 %s；本卡只管理 %s 实例，请先在文件里清理别名实例", name, instance, name)
			}
		}
	}
	merged := stored
	switch {
	case in.ClearHunterKey:
		merged.HunterAPIKey = ""
	case strings.TrimSpace(in.HunterAPIKey) != "":
		merged.HunterAPIKey = strings.TrimSpace(in.HunterAPIKey)
	}
	switch {
	case in.ClearTavilyKey:
		merged.TavilyKey = ""
	case strings.TrimSpace(in.TavilyKey) != "":
		merged.TavilyKey = strings.TrimSpace(in.TavilyKey)
	}
	if in.Proxy != nil {
		proxy, err := ApplyProxyUpdate(stored.Proxy, *in.Proxy)
		if err != nil {
			return reconValues{}, nil, fmt.Errorf("测绘代理保存失败：%w", err)
		}
		merged.Proxy = proxy
	}
	if in.ClearLimit {
		merged.Limit = nil
	} else if in.Limit != nil {
		limit := *in.Limit
		merged.Limit = &limit
	}
	return merged, mergeReconSources(instances, in.Sources), nil
}

// Recon reads the stored recon section and the source instances. A missing
// section is an unconfigured card, not an error; a section the engine would
// reject is.
func (s *Store) Recon() (ReconView, error) {
	_, doc, err := s.readDocument()
	if err != nil {
		return ReconView{}, err
	}
	stored, err := storedRecon(doc)
	if err != nil {
		return ReconView{}, err
	}
	instances, err := gatewayInstances(doc)
	if err != nil {
		return ReconView{}, err
	}
	view := stored.view()
	presence := sourcePresence(instances, view.HunterKeySet)
	view.Sources = cardSources(presence)
	view.Source = reconStatus(view, presence)
	return view, nil
}

// cardSources is the card's read of the sources it manages: presence per
// engine-declared kind.
func cardSources(presence map[string]bool) []ReconSourceView {
	kinds := reconSourceKinds()
	out := make([]ReconSourceView, 0, len(kinds))
	for _, kind := range kinds {
		out = append(out, ReconSourceView{Name: kind, KeySet: presence[kind]})
	}
	return out
}

// ReconClearsKeys reports whether a save explicitly removes a credential. The
// shared-document push preserves stored secrets when the incoming value is
// empty (by design: a model-only save must not drop them), so a clearing save
// cannot take the hot path — the node must restart and read the document that
// no longer carries the key. The settings save uses this to keep that one case
// on the restart path while non-clearing recon changes apply online.
func ReconClearsKeys(in ReconInput) bool {
	if in.ClearHunterKey || in.ClearTavilyKey {
		return true
	}
	for _, source := range in.Sources {
		if source.Clear {
			return true
		}
	}
	return false
}

// ValidateRecon is the save-time gate without writing: the merged sections
// must decode with the engine's own rules before anything is persisted, so a
// rejected save cannot leave the model half of a combined save applied.
func (s *Store) ValidateRecon(in ReconInput) error {
	_, instances, err := s.reconMerge(in)
	if err != nil {
		return err
	}
	return validateReconSources(instances, in)
}

// ReconDiffers reports whether writing in would change the stored sections.
func (s *Store) ReconDiffers(in ReconInput) (bool, error) {
	_, doc, err := s.readDocument()
	if err != nil {
		return false, err
	}
	stored, err := storedRecon(doc)
	if err != nil {
		return false, err
	}
	storedInstances, err := gatewayInstances(doc)
	if err != nil {
		return false, err
	}
	merged, mergedInstances, err := s.reconMerge(in)
	if err != nil {
		return false, err
	}
	return !valuesEqual(merged, stored) || !instancesEqual(mergedInstances, storedInstances), nil
}

func valuesEqual(a, b reconValues) bool {
	if (a.Limit == nil) != (b.Limit == nil) {
		return false
	}
	if a.Limit != nil && *a.Limit != *b.Limit {
		return false
	}
	return a.HunterAPIKey == b.HunterAPIKey && a.TavilyKey == b.TavilyKey && a.Proxy == b.Proxy
}

// instancesEqual renders both mappings the way they would be stored and
// compares the bytes: the stored values are plain scalars, so the rendering
// is canonical.
func instancesEqual(a, b map[string]map[string]any) bool {
	encodedA, err := yaml.Marshal(a)
	if err != nil {
		return false
	}
	encodedB, err := yaml.Marshal(b)
	if err != nil {
		return false
	}
	return string(encodedA) == string(encodedB)
}

// SetRecon writes the merged sections into the operator's document under the
// write lock, comment-preserving, with the legacy nested block migrated up
// first. The whole document is re-validated against the engine's declaration
// graph, so nothing the engine would reject ever reaches disk. An emptied
// section is removed with it — no husk survives.
func (s *Store) SetRecon(in ReconInput) error {
	if s.harness == "" {
		return fmt.Errorf("没有 harness 配置路径：设置 ZRCIN_HARNESS_CONFIG")
	}
	// Keys are credentials, not prose: shape is checked in reconMerge, before
	// anything is persisted.
	merged, mergedInstances, err := s.reconMerge(in)
	if err != nil {
		return err
	}
	if fields := merged.fields(); len(fields) > 0 {
		if _, err := assembly.DocumentSections().Decode("recon", fields); err != nil {
			return err
		}
	}
	if err := validateReconSources(mergedInstances, in); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, doc, err := s.readDocument()
	if err != nil {
		return err
	}
	flattenLegacyExtensions(doc)
	storedInstances, err := gatewayInstances(doc)
	if err != nil {
		return err
	}
	if merged.empty() {
		if section := mapGet(doc, "recon"); section != nil {
			mapDelete(doc, "recon")
		}
	} else if err := merged.writeTo(doc); err != nil {
		return err
	}
	if err := applyGatewayInstances(doc, storedInstances, mergedInstances); err != nil {
		return err
	}
	if err := validateNodeDocument(doc); err != nil {
		return err
	}
	return s.writeHarnessDocument(root)
}

// applyGatewayInstances rewrites the entries a save touched: cleared
// instances lose their key (an instance left empty is removed whole, the
// section with it), changed instances are re-encoded, untouched entries stay
// verbatim.
func applyGatewayInstances(doc *yaml.Node, stored, merged map[string]map[string]any) error {
	var gateway *yaml.Node
	section := func() *yaml.Node {
		if gateway == nil {
			gateway = ensureMapping(doc, "gateway")
		}
		return gateway
	}
	for name := range stored {
		if _, keep := merged[name]; keep {
			continue
		}
		mapDelete(section(), name)
	}
	for name, entry := range merged {
		if old, existed := stored[name]; existed && reflect.DeepEqual(entry, old) {
			continue
		}
		var node yaml.Node
		if err := node.Encode(entry); err != nil {
			return fmt.Errorf("编码 gateway.%s 失败：%w", name, err)
		}
		mapSet(section(), name, &node)
	}
	if gateway != nil && len(gateway.Content) == 0 {
		mapDelete(doc, "gateway")
	}
	return nil
}

// fields renders the merged values as the map the engine's decoder takes. A
// key only present when set — the engine's "unconfigured" spelling is the
// absent key. The real values ride this map, so the decode sees exactly what
// would be stored.
func (v reconValues) fields() map[string]any {
	fields := map[string]any{}
	if strings.TrimSpace(v.HunterAPIKey) != "" {
		fields["hunter_api_key"] = v.HunterAPIKey
	}
	if strings.TrimSpace(v.TavilyKey) != "" {
		fields["tavily_key"] = v.TavilyKey
	}
	if strings.TrimSpace(v.Proxy) != "" {
		fields["proxy"] = v.Proxy
	}
	if v.Limit != nil {
		fields["limit"] = *v.Limit
	}
	return fields
}

// writeTo replaces the document's top-level recon section with the merged
// values. Comments inside a stored section do not survive a value change —
// the section's own text is engine data, and the operator's comments around
// the document are kept.
func (v reconValues) writeTo(doc *yaml.Node) error {
	if v.empty() {
		mapDelete(doc, "recon")
		return nil
	}
	var node yaml.Node
	if err := node.Encode(v.fields()); err != nil {
		return fmt.Errorf("编码 recon 段失败：%w", err)
	}
	mapSet(doc, "recon", &node)
	return nil
}

// SharedProductSections renders the product sections the shared-document push
// carries, after the legacy-spelling migration: the guardrail and jev sections
// the mode switch rides, and the recon/gateway sections that carry the
// passive-recon credentials: the node rebuilds its profile from the pushed
// document, so a saved source key applies without a process restart. A section
// the operator never configured is absent from the payload: the Hub keeps
// whatever it has stored. jev.api_key and every gateway key ride verbatim —
// the Hub document stores the same class of credential the llm section
// already carries.
func (s *Store) SharedProductSections() (map[string]map[string]any, error) {
	if s.harness == "" {
		return nil, fmt.Errorf("没有 harness 配置路径：设置 ZRCIN_HARNESS_CONFIG")
	}
	_, doc, err := s.readDocument()
	if err != nil {
		return nil, err
	}
	flattenLegacyExtensions(doc)
	out := map[string]map[string]any{}
	for _, key := range []string{"guardrail", "jev", "recon", "gateway"} {
		fields, err := yamlSectionToMap(doc, key)
		if err != nil {
			return nil, err
		}
		if len(fields) > 0 {
			out[key] = fields
		}
	}
	return out, nil
}

// yamlSectionToMap renders one top-level section as the plain map the engine's
// Decode consumes; an absent section decodes as an empty one (the section's
// own defaults apply).
func yamlSectionToMap(doc *yaml.Node, key string) (map[string]any, error) {
	out := map[string]any{}
	if section := mapGet(doc, key); section != nil {
		data, err := yaml.Marshal(section)
		if err != nil {
			return nil, fmt.Errorf("编码 harness 配置的 %s 段：%w", key, err)
		}
		if err := yaml.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("解析 harness 配置的 %s 段：%w", key, err)
		}
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}
