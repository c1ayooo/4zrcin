// Kinds are the library's twelve top-level directories.
// The registry is the one list of kinds: the console reads it from the API,
// and every path, extension, structure and identity rule lives here.
package rules

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// The kind identifiers are also the directory names under the library root.
const (
	KindFingers       = "fingers"
	KindPOCs          = "pocs"
	KindDicts         = "dicts"
	KindSprayRules    = "spray-rules"
	KindSprayCommon   = "spray-common"
	KindExtract       = "extract"
	KindPort          = "port"
	KindWorkflows     = "workflows"
	KindZombieRules   = "zombie-rules"
	KindZombieCommon  = "zombie-common"
	KindProton        = "proton"
	KindProtonFilters = "proton-filters"
)

// What names a row inside its kind.
const (
	identityName = "name"
	identityID   = "id"
	identityKey  = "key"
	identityFile = "file"
	identityNone = "none"
)

// KindSpec is one row of the registry the console reads from /api/rules/kinds.
type KindSpec struct {
	ID         string   `json:"id"`
	Label      string   `json:"label"`
	Extensions []string `json:"extensions"`
	// Format is the source shape in one line, shown above the editor.
	Format string `json:"format"`
	// Layout says where files live and what the identity is.
	Layout string `json:"layout"`
	// Identity is one of name / id / key / file / none.
	Identity string `json:"identity"`
	// BuiltinContent says whether the node reports the built-in text as well
	// as the list. Fingerprints and POCs do; the other kinds report names and
	// counts only.
	BuiltinContent bool `json:"builtin_content"`
	// Category says the kind sorts its files into one category level below
	// the kind directory (fingerprints' tag).
	Category bool `json:"category"`
	// Routes lists the subdirectories a routed kind writes into. Proton has
	// three (keys, spray, spray-proton), one per resource key the brick feeds.
	Routes []string `json:"routes,omitempty"`
	// PerCall marks a kind the library does not take: it is used per
	// invocation through the tool's own flag. Every write path refuses it and
	// the console disables it in the kind pickers.
	PerCall bool `json:"per_call"`
	// PerCallHint is the per-invocation spelling that replaces the library
	// entry, named in the refusal.
	PerCallHint string `json:"per_call_hint,omitempty"`
	// Example is a minimal file for the editor's first paint. Only the shapes
	// the library already documents carry one.
	Example string `json:"example,omitempty"`
}

// ErrPerCall refuses a library write for a kind that is used per invocation.
var ErrPerCall = errors.New("按次使用，不进库")

// protonRoutes are the subdirectories the brick routes proton templates by;
// the directory decides which resource key receives the template.
var protonRoutes = []string{"keys", "spray", "spray-proton"}

func protonRouteValid(route string) bool {
	for _, candidate := range protonRoutes {
		if route == candidate {
			return true
		}
	}
	return false
}

// protonRouteOf returns the route segment of a routed proton path, or "" for
// a flat path (the legacy layout).
func protonRouteOf(path string) string {
	parts := strings.Split(path, "/")
	if len(parts) >= 3 && parts[0] == KindProton && protonRouteValid(parts[1]) {
		return parts[1]
	}
	return ""
}

// flatProtonPath reports a proton path with no route. Reads and deletes still
// accept it so a file an older version left behind can be inspected and
// removed; every write path refuses it and names the three routes.
func flatProtonPath(path string) bool {
	parts := strings.Split(path, "/")
	return parts[0] == KindProton && (len(parts) < 3 || !protonRouteValid(parts[1]))
}

func protonRouteError() error {
	return fmt.Errorf("proton 模板放在 proton/<路由>/<文件名>.yaml，路由是 %s", strings.Join(protonRoutes, "、"))
}

// protonWritePath refuses a flat proton path on a write path. The legacy
// layout is readable and deletable, but a new write must land in a route the
// brick loads.
func protonWritePath(path string) error {
	if flatProtonPath(path) {
		return protonRouteError()
	}
	return nil
}

// perCallError explains why a kind cannot enter the library and how it is
// used instead.
func perCallError(spec KindSpec) error {
	return fmt.Errorf("%s%w：%s", spec.Label, ErrPerCall, spec.PerCallHint)
}

// perCallPath rejects a library-relative path whose kind is per-call. Reads
// and deletes still accept such paths so a file an older version left behind
// can be inspected and cleaned up; writes do not.
func perCallPath(path string) error {
	spec, ok := kindSpecOf(path)
	if ok && spec.PerCall {
		return perCallError(spec)
	}
	return nil
}

var kindSpecs = []KindSpec{
	{
		ID: KindFingers, Label: "指纹", Extensions: []string{".yaml", ".yml"},
		Format:   "YAML 列表，每条有 name 与 rule",
		Layout:   "fingers/<分类>/<文件名>.yaml；分类即 tag，执行者生成的放 fingers/gen/",
		Identity: identityName, BuiltinContent: true, Category: true,
		Example: "- name: my-fingerprint\n  rule:\n    - regexps:\n        body:\n          - marker-in-the-response\n",
	},
	{
		ID: KindPOCs, Label: "POC", Extensions: []string{".yaml", ".yml"},
		Format:   "nuclei 模板，单文档或列表；身份是 id",
		Layout:   "pocs/<文件名>.yaml；执行者生成的放 pocs/gen/",
		Identity: identityID, BuiltinContent: true,
		Example: "id: my-poc\ninfo:\n  name: My POC\n  severity: info\n# scan 只对命中这些指纹的目标跑这条 POC；不写则只有直接调用 neutron 时才会跑\nfinger:\n  - fingerprint-name\nhttp:\n  - method: GET\n    path:\n      - \"{{BaseURL}}/\"\n    matchers:\n      - type: status\n        status:\n          - 200\n",
	},
	{
		ID: KindDicts, Label: "字典", Extensions: []string{".txt"},
		Format: "每行一个词", Layout: "dicts/<文件名>.txt；执行者生成的放 dicts/gen/",
		Identity: identityFile,
	},
	{
		ID: KindSprayRules, Label: "spray 规则", Extensions: []string{".rule"},
		Format: "words 规则 DSL，每行一条", Layout: "spray-rules/<文件名>.rule；执行者生成的放 spray-rules/gen/",
		Identity: identityFile,
	},
	{
		ID: KindSprayCommon, Label: "spray 关键字", Extensions: []string{".yaml", ".yml"},
		Format: "YAML 映射，键名是身份", Layout: "spray-common/<文件名>.yaml；执行者生成的放 spray-common/gen/",
		Identity: identityKey,
	},
	{
		ID: KindExtract, Label: "extract", Extensions: []string{".yaml", ".yml"},
		Format: "YAML 列表，每条有 name", Layout: "extract/<文件名>.yaml；执行者生成的放 extract/gen/",
		Identity: identityName,
	},
	{
		ID: KindPort, Label: "端口表", Extensions: []string{".yaml", ".yml"},
		Format: "YAML 列表，每条有 name", Layout: "port/<文件名>.yaml；执行者生成的放 port/gen/",
		Identity: identityName, PerCall: true, PerCallHint: "gogo --port-config <文件>",
	},
	{
		ID: KindWorkflows, Label: "workflow", Extensions: []string{".yaml", ".yml"},
		Format: "YAML 列表，每条有 name；同名并列", Layout: "workflows/<文件名>.yaml；执行者生成的放 workflows/gen/",
		Identity: identityName, PerCall: true, PerCallHint: "gogo -w <workflow 文件>",
	},
	{
		ID: KindZombieRules, Label: "zombie 规则", Extensions: []string{".rule"},
		Format: "words 规则 DSL，每行一条", Layout: "zombie-rules/<文件名>.rule；执行者生成的放 zombie-rules/gen/",
		Identity: identityFile, PerCall: true, PerCallHint: "zombie --pwdrule/--userrule <文件>",
	},
	{
		ID: KindZombieCommon, Label: "zombie 口令", Extensions: []string{".yaml", ".yml"},
		Format: "YAML 映射，键名是身份", Layout: "zombie-common/<文件名>.yaml；执行者生成的放 zombie-common/gen/",
		Identity: identityKey, PerCall: true, PerCallHint: "zombie --pwdrule/--userrule <文件>",
	},
	{
		ID: KindProton, Label: "proton 模板", Extensions: []string{".yaml", ".yml"},
		Format:   "YAML 模板，单文档或列表；身份是 id",
		Layout:   "proton/<keys|spray|spray-proton>/<文件名>.yaml；子目录决定写哪个资源键，执行者生成的放 proton/<路由>/gen/；旧的 proton/<文件名>.yaml 仍可读、可删",
		Identity: identityID, Routes: protonRoutes,
		Example: "id: my-proton-template\ninfo:\n  name: My Proton Template\nfile:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - marker-in-the-response\n",
	},
	{
		ID: KindProtonFilters, Label: "proton 过滤", Extensions: []string{".yaml", ".yml"},
		Format: "YAML，无身份", Layout: "proton-filters/<文件名>.yaml；执行者生成的放 proton-filters/gen/",
		Identity: identityNone,
	},
}

// Kinds returns the registry in console order.
func Kinds() []KindSpec {
	out := make([]KindSpec, len(kindSpecs))
	copy(out, kindSpecs)
	return out
}

// KindByID looks a kind up by its directory name.
func KindByID(id string) (KindSpec, bool) {
	for _, spec := range kindSpecs {
		if spec.ID == id {
			return spec, true
		}
	}
	return KindSpec{}, false
}

// kindSpecOf reads the kind from a library-relative path's first segment.
func kindSpecOf(path string) (KindSpec, bool) {
	first, _, _ := strings.Cut(strings.TrimSpace(path), "/")
	return KindByID(first)
}

// acceptsExtension says whether a file name has one of the kind's extensions.
func (spec KindSpec) acceptsExtension(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, allowed := range spec.Extensions {
		if ext == allowed {
			return true
		}
	}
	return false
}

// primaryExtension is the extension a derived file name uses.
func (spec KindSpec) primaryExtension() string {
	if len(spec.Extensions) == 0 {
		return ".yaml"
	}
	return spec.Extensions[0]
}

// isRuleName says whether any kind accepts the file name's extension; other
// files in an archive are skipped with a reason.
func isRuleName(name string) bool {
	for _, spec := range kindSpecs {
		if spec.acceptsExtension(name) {
			return true
		}
	}
	return false
}

// generatedPath is true when the entry sits under a generated area: the
// executioner's scratch directory, which the console calls "generated".
// Proton puts it one level deeper (proton/<route>/gen/) because the route is
// part of the address.
func generatedPath(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) < 3 {
		return false
	}
	if parts[1] == "gen" {
		return true
	}
	return parts[0] == KindProton && protonRouteValid(parts[1]) && len(parts) >= 4 && parts[2] == "gen"
}

// originOf names the layer from the path alone; the node's report can add
// that it was generated, but a promoted file is the operator's again.
func originOf(path string) string {
	if generatedPath(path) {
		return OriginGenerated
	}
	return OriginInstance
}

// identityOf is the value two rules of one kind are the same by. Workflows
// allow names to stand side by side and proton filters have no identity, so
// neither takes part in the built-in covering rule.
func identityOf(row Rule) string {
	switch row.Kind {
	case KindPOCs, KindProton:
		if row.ID != "" {
			return row.ID
		}
		return row.Name
	case KindFingers, KindExtract, KindPort, KindDicts, KindSprayRules, KindZombieRules, KindSprayCommon, KindZombieCommon:
		return row.Name
	}
	return ""
}

// kindCoversBuiltins says whether an instance row of this kind can take a
// built-in row's place (same identity).
func kindCoversBuiltins(kind string) bool {
	return kind != KindWorkflows && kind != KindProtonFilters
}

// fileStem is the file name without its extension, used as the name of a
// file-identity rule (a dictionary or a rule file).
func fileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// parseInstance reads the rows of one instance file and rejects what the node
// would reject anyway. Whether it compiles is the node's verdict and comes
// back in its report.
func parseInstance(path string, data []byte) ([]Rule, error) {
	if !isRuleName(path) {
		return nil, ErrNotFound
	}
	spec, ok := kindSpecOf(path)
	if !ok {
		return nil, ErrNotFound
	}
	base := Rule{Kind: spec.ID, Path: path, Origin: originOf(path), Size: int64(len(data)), Revision: revision(data)}
	switch spec.ID {
	case KindFingers:
		fingers, err := parseFingers(data)
		if err != nil {
			return nil, err
		}
		if len(fingers) == 0 {
			return nil, errors.New("指纹文件必须是一个非空列表")
		}
		rows := make([]Rule, 0, len(fingers))
		for i, finger := range fingers {
			if finger.Name == "" || finger.Rule.Kind == 0 {
				return nil, fmt.Errorf("第 %d 条指纹缺少 name 或 rule", i+1)
			}
			protocol := finger.Protocol
			if protocol == "" {
				protocol = "http"
			}
			row := base
			row.Name, row.Tags, row.Protocol = finger.Name, finger.Tags, protocol
			rows = append(rows, row)
		}
		return rows, nil
	case KindPOCs:
		docs, err := parseTemplateDocs(data)
		if err != nil {
			return nil, err
		}
		var rows []Rule
		for i := range docs {
			row, err := pocRow(base, docs[i])
			if err != nil {
				return nil, fmt.Errorf("第 %d 个 POC：%w", i+1, err)
			}
			rows = append(rows, row)
		}
		return rows, nil
	case KindProton:
		docs, err := parseTemplateDocs(data)
		if err != nil {
			return nil, err
		}
		// The brick's proton parser holds one template per file.
		if len(docs) != 1 {
			return nil, errors.New("一个 proton 文件只能有一条模板")
		}
		row, err := protonRow(base, docs[0])
		if err != nil {
			return nil, err
		}
		return []Rule{row}, nil
	case KindDicts, KindSprayRules, KindZombieRules:
		lines := textLines(data)
		if lines == 0 {
			return nil, errors.New("文件是空的")
		}
		base.Name, base.Lines = fileStem(path), lines
		return []Rule{base}, nil
	case KindSprayCommon, KindZombieCommon:
		rows, err := parseMappingRows(base, data)
		if err != nil {
			return nil, err
		}
		return rows, nil
	case KindExtract, KindPort, KindWorkflows:
		rows, err := parseNamedRows(base, data)
		if err != nil {
			return nil, err
		}
		return rows, nil
	case KindProtonFilters:
		if err := parseProtonFilters(fileStem(path), data); err != nil {
			return nil, err
		}
		base.Name = fileStem(path)
		return []Rule{base}, nil
	}
	return nil, ErrNotFound
}

// parseTemplateDocs reads a nuclei/proton style file: one mapping, or a list
// of them.
func parseTemplateDocs(data []byte) ([]*yaml.Node, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("不是合法的 YAML：%v", err)
	}
	if len(document.Content) == 0 {
		return nil, errors.New("文件是空的")
	}
	root := document.Content[0]
	switch root.Kind {
	case yaml.SequenceNode:
		if len(root.Content) == 0 {
			return nil, errors.New("列表是空的")
		}
		docs := make([]*yaml.Node, 0, len(root.Content))
		for i := range root.Content {
			docs = append(docs, root.Content[i])
		}
		return docs, nil
	case yaml.MappingNode:
		return []*yaml.Node{root}, nil
	}
	return nil, errors.New("顶层必须是映射或列表")
}

func pocRow(base Rule, node *yaml.Node) (Rule, error) {
	var doc pocDoc
	if err := node.Decode(&doc); err != nil {
		return Rule{}, fmt.Errorf("不是合法的模板：%v", err)
	}
	if !idPattern.MatchString(doc.ID) {
		return Rule{}, errors.New("缺少合法的 id（只允许字母、数字和 . _ -）")
	}
	row := base
	row.ID, row.Severity, row.Tags, row.Fingers = doc.ID, doc.Info.Severity, splitTags(doc.Info.Tags), doc.Fingers
	row.CVEs = normalizeCVEs(doc.Info.Classification.CVEID)
	row.Name = doc.Info.Name
	if row.Name == "" {
		row.Name = doc.ID
	}
	return row, nil
}

func protonRow(base Rule, node *yaml.Node) (Rule, error) {
	var doc pocDoc
	if err := node.Decode(&doc); err != nil {
		return Rule{}, fmt.Errorf("不是合法的模板：%v", err)
	}
	if !idPattern.MatchString(doc.ID) {
		return Rule{}, errors.New("缺少合法的 id（只允许字母、数字和 . _ -）")
	}
	if len(doc.File) == 0 {
		return Rule{}, errors.New("proton 模板缺少 file 请求（至少一条）")
	}
	row := base
	row.ID, row.Severity, row.Tags = doc.ID, doc.Info.Severity, splitTags(doc.Info.Tags)
	row.Name = doc.Info.Name
	if row.Name == "" {
		row.Name = doc.ID
	}
	return row, nil
}

// parseMappingRows lists one row per top-level key; the key is the identity
// of a "common" kind.
func parseMappingRows(base Rule, data []byte) ([]Rule, error) {
	var mapping map[string]any
	if err := yaml.Unmarshal(data, &mapping); err != nil {
		return nil, fmt.Errorf("不是合法的 YAML 映射：%v", err)
	}
	if len(mapping) == 0 {
		return nil, errors.New("映射是空的")
	}
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		if key = strings.TrimSpace(key); key != "" {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("映射里没有键")
	}
	sort.Strings(keys)
	rows := make([]Rule, 0, len(keys))
	for _, key := range keys {
		row := base
		row.Name, row.Lines = key, 1
		rows = append(rows, row)
	}
	return rows, nil
}

// parseNamedRows lists one row per entry of a YAML list of named mappings.
func parseNamedRows(base Rule, data []byte) ([]Rule, error) {
	var items []struct {
		Name string   `yaml:"name"`
		Tag  []string `yaml:"tag"`
		Tags []string `yaml:"tags"`
	}
	if err := yaml.Unmarshal(data, &items); err != nil {
		return nil, fmt.Errorf("不是合法的 YAML 列表：%v", err)
	}
	if len(items) == 0 {
		return nil, errors.New("列表是空的")
	}
	rows := make([]Rule, 0, len(items))
	for i, item := range items {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			return nil, fmt.Errorf("第 %d 条缺少 name", i+1)
		}
		row := base
		row.Name = name
		row.Tags = append(append([]string{}, item.Tag...), item.Tags...)
		rows = append(rows, row)
	}
	return rows, nil
}

// protonFilterDoc is the filter file's shape: the brick's proton parser reads
// the same six groups and refuses a file with none.
type protonFilterDoc struct {
	Always     []string `yaml:"always"`
	Executable []string `yaml:"executable"`
	Archive    []string `yaml:"archive"`
	Document   []string `yaml:"document"`
	Misc       []string `yaml:"misc"`
	Skip       []string `yaml:"skip"`
}

// parseProtonFilters applies the brick's filter-file rule: directories.yaml
// carries the skip list; extensions.yaml (or any other base) carries the
// extension groups, unless a skip list with no always/executable makes it a
// directory file.
func parseProtonFilters(base string, data []byte) error {
	var doc protonFilterDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("不是合法的 YAML 映射：%v", err)
	}
	if base == "directories" || (base != "extensions" && len(doc.Skip) > 0 && len(doc.Always) == 0 && len(doc.Executable) == 0) {
		if nonEmptyCount(doc.Skip) == 0 {
			return errors.New("skip 列表是空的")
		}
		return nil
	}
	if nonEmptyCount(doc.Always)+nonEmptyCount(doc.Executable)+nonEmptyCount(doc.Archive)+nonEmptyCount(doc.Document)+nonEmptyCount(doc.Misc) == 0 {
		return errors.New("没有可用的扩展名分组（always/executable/archive/document/misc）")
	}
	return nil
}

func nonEmptyCount(values []string) int {
	count := 0
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			count++
		}
	}
	return count
}

// textLines counts the non-empty lines of a dictionary or rule DSL file.
func textLines(data []byte) int {
	lines := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) != "" {
			lines++
		}
	}
	return lines
}

// syntheticPath is a well-formed path of the kind, used to validate content
// before a real path is known.
func syntheticPath(spec KindSpec) string {
	switch spec.ID {
	case KindFingers:
		return "fingers/custom/synthetic.yaml"
	case KindPOCs:
		return "pocs/synthetic.yaml"
	case KindProton:
		return "proton/keys/synthetic.yaml"
	}
	return spec.ID + "/synthetic" + spec.primaryExtension()
}

// DerivePath names a new file for a pasted or generated rule. With no kind it
// keeps the legacy content detection (a POC by id, a fingerprint list by its
// first name); with a kind it validates the content against that kind and
// names the file from the kind's identity.
func DerivePath(kind, content, category, name string) (string, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		if docs, err := parseTemplateDocs([]byte(content)); err == nil {
			if row, err := pocRow(Rule{Kind: KindPOCs}, docs[0]); err == nil && row.ID != "" {
				return "pocs/" + row.ID + ".yaml", nil
			}
		}
		fingers, err := parseFingers([]byte(content))
		if err != nil || len(fingers) == 0 || fingers[0].Name == "" {
			return "", errors.New("既不是带 id 的 POC，也不是带 name 的指纹列表")
		}
		if category = strings.TrimSpace(category); category == "" {
			category = "custom"
		}
		return "fingers/" + category + "/" + slug(fingers[0].Name) + ".yaml", nil
	}
	spec, ok := KindByID(kind)
	if !ok {
		return "", fmt.Errorf("未知的规则种类：%s", kind)
	}
	if spec.PerCall {
		return "", perCallError(spec)
	}
	rows, err := parseInstance(syntheticPath(spec), []byte(content))
	if err != nil {
		return "", err
	}
	stem := strings.TrimSpace(name)
	if stem == "" {
		switch spec.Identity {
		case identityFile:
			return "", errors.New("这个种类用文件名作身份，需要 name")
		case identityNone:
			return "", errors.New("这个种类没有身份，需要 name 指定文件名")
		default:
			stem = rows[0].Name
			if rows[0].ID != "" && spec.Identity == identityID {
				stem = rows[0].ID
			}
		}
	}
	var path string
	switch spec.ID {
	case KindFingers:
		if category = strings.TrimSpace(category); category == "" {
			category = "custom"
		}
		path = "fingers/" + category + "/" + slug(stem) + ".yaml"
	case KindPOCs:
		path = "pocs/" + slug(stem) + ".yaml"
	case KindProton:
		// The route is part of the address: the brick routes proton templates
		// by their subdirectory, so a new template must name one.
		route := strings.TrimSpace(category)
		if route == "" {
			return "", protonRouteError()
		}
		if !protonRouteValid(route) {
			return "", fmt.Errorf("未知的 proton 路由：%s（可选 %s）", route, strings.Join(protonRoutes, "、"))
		}
		path = "proton/" + route + "/" + slug(stem) + spec.primaryExtension()
	default:
		path = spec.ID + "/" + slug(stem) + spec.primaryExtension()
	}
	return CleanPath(path)
}
