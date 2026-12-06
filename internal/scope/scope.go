// Package scope is the control-plane side of the node's fence extensions
// (docs/upstream-backlog.md #12): the project scope-rule table, the instance
// red lines and the per-project egress binding, validated at save time and
// turned into turn extensions at dispatch time.
//
// The wire schema is the harness fork's own Go types (exts/4zfence/scoperules,
// exts/4zfence/globalfence, aop/payloads): this package stores and emits them
// verbatim instead of declaring a second schema, so the two sides cannot
// drift. What it adds is the strictness the write path needs: the node drops
// an unusable row with a warning and judges the rest, while a save here
// refuses the whole table and names every offending field — a table that
// passes Validate* loses no row on the node.
package scope

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"github.com/chainreactors/cyber/exts/4zfence/globalfence"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// FieldError names one offending input field. Field paths index into the
// arrays the console renders ("rules[3].host"), so the UI can put the message
// on the exact row.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e FieldError) Error() string { return e.Field + "：" + e.Message }

func errf(field, format string, args ...any) FieldError {
	return FieldError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// MaxScopeRules is the node's rule-table cap (scoperules maxRules): the two
// sides must accept the same set, or a saved table would fail to register.
const MaxScopeRules = 512

// MaxFenceRows bounds each red-line list on the instance side.
const MaxFenceRows = 512

// ValidateScopeRules judges one project rule table the way the write path
// must: every row the node would drop with a warning is a refused save here.
// It is unconditional — a disabled table with a bad row is still refused, so
// flipping the switch later cannot spring a surprise.
func ValidateScopeRules(set scoperules.Set) []FieldError {
	var errs []FieldError
	if !validScopeAction(set.DefaultAction) {
		errs = append(errs, errf("default_action", "default_action 只能是 record/review/block（收到 %q）", set.DefaultAction))
	}
	if len(set.Rules) > MaxScopeRules {
		errs = append(errs, errf("rules", "规则表最多 %d 行（收到 %d 行）", MaxScopeRules, len(set.Rules)))
	}
	seen := map[string]bool{}
	for i, rule := range set.Rules {
		field := fmt.Sprintf("rules[%d]", i)
		errs = append(errs, validateRow(field, seen, rule.ID, rule.Action, rule.Host, rule.PathPrefix, rule.Method)...)
	}
	errs = append(errs, validateCommandSection(&set.Command, seen)...)
	return errs
}

// validateRow checks one traffic row: action enum, unique id, host shape
// (*, domain, CIDR), path prefix (/...) and method (* or |-joined verbs).
func validateRow(field string, seen map[string]bool, id, action, host, pathPrefix, method string) []FieldError {
	var errs []FieldError
	if strings.TrimSpace(id) == "" {
		errs = append(errs, errf(field+".id", "规则 id 不能为空"))
	} else if seen[id] {
		errs = append(errs, errf(field+".id", "规则 id %q 重复", id))
	} else {
		seen[id] = true
	}
	if !validScopeAction(action) {
		errs = append(errs, errf(field+".action", "action 只能是 record/review/block（收到 %q）", action))
	}
	if !hostShapeOK(host) {
		errs = append(errs, errf(field+".host", "host 只能是 *、域名（含子域树）或 CIDR 网段（收到 %q）", host))
	}
	if p := strings.TrimSpace(pathPrefix); p != "" && !strings.HasPrefix(p, "/") {
		errs = append(errs, errf(field+".path_prefix", "path_prefix 必须以 / 开头（收到 %q）", pathPrefix))
	}
	if !methodShapeOK(method) {
		errs = append(errs, errf(field+".method", "method 只能是 * 或用 | 连接的 HTTP 动词（收到 %q）", method))
	}
	return errs
}

// validateCommandSection checks the command-fence half of the same table. The
// ids share one namespace with the traffic rows: a verdict names the rule id,
// and two rows answering to one id would make "which rule hit" ambiguous.
func validateCommandSection(section *scoperules.CommandSection, seen map[string]bool) []FieldError {
	var errs []FieldError
	if section.Enabled && !validScopeAction(section.DefaultAction) {
		errs = append(errs, errf("command.default_action", "command.default_action 只能是 record/review/block（收到 %q）", section.DefaultAction))
	}
	if len(section.Rules) > MaxScopeRules {
		errs = append(errs, errf("command.rules", "命令规则最多 %d 行（收到 %d 行）", MaxScopeRules, len(section.Rules)))
	}
	for i, rule := range section.Rules {
		field := fmt.Sprintf("command.rules[%d]", i)
		if strings.TrimSpace(rule.ID) == "" {
			errs = append(errs, errf(field+".id", "规则 id 不能为空"))
		} else if seen[rule.ID] {
			errs = append(errs, errf(field+".id", "规则 id %q 重复", rule.ID))
		} else {
			seen[rule.ID] = true
		}
		if !validScopeAction(rule.Action) {
			errs = append(errs, errf(field+".action", "action 只能是 record/review/block（收到 %q）", rule.Action))
		}
		if !commandTargetOK(rule.Target) {
			errs = append(errs, errf(field+".target", "target 只能是 *、域名、IP 或 CIDR 网段（收到 %q）", rule.Target))
		}
		if content := strings.TrimSpace(rule.Content); content == "" {
			errs = append(errs, errf(field+".content", "content 不能为空：填命令正则，或 * 匹配全部"))
		} else if content != "*" {
			if _, err := regexp.Compile(content); err != nil {
				errs = append(errs, errf(field+".content", "正则无法编译：%v", err))
			}
		}
	}
	return errs
}

func validScopeAction(action string) bool {
	return action == scoperules.ActionRecord || action == scoperules.ActionReview || action == scoperules.ActionBlock
}

// methodShapeOK accepts "*" (or empty, judged as *), or |-joined HTTP verbs.
// Verbs are letters only: "get,post" is a typo the fence would judge as a
// literal method name that never matches.
func methodShapeOK(method string) bool {
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" || method == "*" {
		return true
	}
	for _, verb := range strings.Split(method, "|") {
		verb = strings.TrimSpace(verb)
		if verb == "" {
			return false
		}
		for _, r := range verb {
			if r < 'A' || r > 'Z' {
				return false
			}
		}
	}
	return true
}

// hostShapeOK mirrors the fence's host vocabulary: "*", a bare hostname (the
// row covers its subdomain tree), or a CIDR prefix the node can parse.
func hostShapeOK(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" || len(host) > 253 {
		return false
	}
	if host == "*" {
		return true
	}
	if strings.Contains(host, "/") {
		_, err := netip.ParsePrefix(host)
		return err == nil
	}
	body := strings.TrimPrefix(strings.TrimPrefix(host, "*."), ".")
	if body == "" || strings.Contains(body, "*") || strings.Contains(body, "/") {
		return false
	}
	for _, label := range strings.Split(body, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
				return false
			}
		}
	}
	return true
}

// commandTargetOK mirrors scoperules.validCommandTarget (unexported upstream,
// exts/4zfence/scoperules/commandscope.go, BSD-style fork of chainreactors):
// the command fence's target vocabulary — "*", an IP or CIDR, or a bare
// domain (letters/digits/hyphen labels, no underscore) — kept behavior-for-
// behavior so the control plane refuses exactly what the node would drop.
func commandTargetOK(raw string) bool {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "*" {
		return true
	}
	if raw == "" || strings.ContainsAny(raw, " \t\r\n@") {
		return false
	}
	// One slash with a leading address is CIDR shape; parse it as a prefix.
	if strings.Count(raw, "/") == 1 && !strings.HasPrefix(raw, "/") {
		_, err := netip.ParsePrefix(raw)
		return err == nil
	}
	if strings.Contains(raw, "/") {
		return false
	}
	if _, err := netip.ParseAddr(strings.Trim(raw, "[]")); err == nil {
		return true
	}
	for _, label := range strings.Split(strings.TrimSuffix(raw, "."), ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// FenceConfig is the instance red lines as the console saves them: three
// operator lists, each with its own switch. A disabled list keeps its rows
// but judges nothing, so flipping it back on needs no retype. The engine's
// built-in non-executable list is not managed here; the wire payload always
// carries the factory state (on) for it.
type FenceConfig struct {
	EnabledCommands     bool           `json:"enabled_commands"`
	Commands            []FenceCommand `json:"commands,omitempty"`
	EnabledDomains      bool           `json:"enabled_domains"`
	Domains             []FenceDomain  `json:"domains,omitempty"`
	EnabledAllowDomains bool           `json:"enabled_allow_domains"`
	AllowDomains        []FenceDomain  `json:"allow_domains,omitempty"`
}

// FenceCommand is one never-execute (or always-ask) command pattern.
type FenceCommand struct {
	ID      string `json:"id"`
	Pattern string `json:"pattern"`
	Desc    string `json:"desc,omitempty"`
	Action  string `json:"action"` // deny | review
}

// FenceDomain is one never-reach (or always-allowed) identity: a bare domain
// with its subdomain tree, or a CIDR block.
type FenceDomain struct {
	ID   string `json:"id"`
	Host string `json:"host"`
}

// Empty reports whether the operator has stored nothing at all: an empty
// config rides no turn (the unconfigured state), while any saved list rides
// every turn even when its switch is off — the node then judges nothing but
// keeps seeing the operator's table.
func (c FenceConfig) Empty() bool {
	return !c.EnabledCommands && len(c.Commands) == 0 &&
		!c.EnabledDomains && len(c.Domains) == 0 &&
		!c.EnabledAllowDomains && len(c.AllowDomains) == 0
}

// WireSet renders the config as the node parses it. BuiltinEnabled is the
// factory state on purpose: 4zrcin does not manage the engine's built-in
// non-executable list, and globalfence.Set reads an absent key as on — but a
// marshaled false would switch it off, so the field is set explicitly.
func (c FenceConfig) WireSet() globalfence.Set {
	set := globalfence.Set{BuiltinEnabled: true}
	set.EnabledCommands = c.EnabledCommands
	for _, cmd := range c.Commands {
		set.Commands = append(set.Commands, globalfence.CommandRule{
			ID: cmd.ID, Pattern: cmd.Pattern, Desc: cmd.Desc, Action: cmd.Action,
		})
	}
	set.EnabledDomains = c.EnabledDomains
	for _, d := range c.Domains {
		set.Domains = append(set.Domains, globalfence.DomainRule{ID: d.ID, Host: d.Host})
	}
	set.EnabledAllowDomains = c.EnabledAllowDomains
	for _, d := range c.AllowDomains {
		set.AllowDomains = append(set.AllowDomains, globalfence.DomainRule{ID: d.ID, Host: d.Host})
	}
	return set
}

// ValidateFence judges one instance red-line config. Same contract as
// ValidateScopeRules: every row the node would refuse or drop is a refused
// save here, and the allow list additionally forbids the two shapes that
// would unfence everything ("*" and a zero-length CIDR).
func ValidateFence(cfg FenceConfig) []FieldError {
	var errs []FieldError
	seen := map[string]bool{}
	if len(cfg.Commands) > MaxFenceRows {
		errs = append(errs, errf("commands", "命令红线最多 %d 行（收到 %d 行）", MaxFenceRows, len(cfg.Commands)))
	}
	for i, cmd := range cfg.Commands {
		field := fmt.Sprintf("commands[%d]", i)
		errs = append(errs, fenceIDErr(field+".id", seen, cmd.ID)...)
		if strings.TrimSpace(cmd.Pattern) == "" {
			errs = append(errs, errf(field+".pattern", "命令正则不能为空"))
		} else if _, err := regexp.Compile(cmd.Pattern); err != nil {
			errs = append(errs, errf(field+".pattern", "正则无法编译：%v", err))
		}
		if cmd.Action != globalfence.ActionDeny && cmd.Action != globalfence.ActionReview {
			errs = append(errs, errf(field+".action", "action 只能是 deny/review（收到 %q）", cmd.Action))
		}
	}
	errs = append(errs, validateFenceDomains("domains", cfg.EnabledDomains || len(cfg.Domains) > 0, cfg.Domains, seen, false)...)
	errs = append(errs, validateFenceDomains("allow_domains", cfg.EnabledAllowDomains || len(cfg.AllowDomains) > 0, cfg.AllowDomains, seen, true)...)
	return errs
}

func validateFenceDomains(field string, _ bool, domains []FenceDomain, seen map[string]bool, allow bool) []FieldError {
	var errs []FieldError
	if len(domains) > MaxFenceRows {
		errs = append(errs, errf(field, "%s 最多 %d 行（收到 %d 行）", field, MaxFenceRows, len(domains)))
	}
	for i, d := range domains {
		row := fmt.Sprintf("%s[%d]", field, i)
		errs = append(errs, fenceIDErr(row+".id", seen, d.ID)...)
		if !hostShapeOK(d.Host) {
			errs = append(errs, errf(row+".host", "host 只能是域名（含裸域与子域树）或 CIDR 网段（收到 %q）", d.Host))
			continue
		}
		if allow && !allowHostShapeOK(d.Host) {
			errs = append(errs, errf(row+".host", "放行行不能是 %q：放行全部等于关闭项目围栏", d.Host))
		}
	}
	return errs
}

func allowHostShapeOK(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "*" {
		return false
	}
	if strings.Contains(host, "/") {
		prefix, err := netip.ParsePrefix(host)
		return err == nil && prefix.Bits() != 0
	}
	return true
}

func fenceIDErr(field string, seen map[string]bool, id string) []FieldError {
	if strings.TrimSpace(id) == "" {
		return []FieldError{errf(field, "规则 id 不能为空")}
	}
	if seen[id] {
		return []FieldError{errf(field, "规则 id %q 重复", id)}
	}
	seen[id] = true
	return nil
}

// ValidateEgressURL judges one per-project egress binding. The node dials the
// URL verbatim, so it must name a dialable http(s)/socks endpoint up front —
// and the credentials mask the read API produces is not a dialable endpoint,
// it is an editing placeholder that must never round-trip into a save.
func ValidateEgressURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("出口地址不能为空：填代理 URL，例如 http://127.0.0.1:8080")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("出口地址不是合法 URL：%q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("出口地址缺少主机：%q", raw)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return fmt.Errorf("出口地址的 scheme 只支持 http/https/socks5/socks5h（收到 %q）", u.Scheme)
	}
	if u.User != nil && hasUserinfoMask(raw) {
		return fmt.Errorf("出口地址带着凭据掩码 ***：请填完整地址，或保留掩码以沿用已存凭据")
	}
	return nil
}

// hasUserinfoMask checks the raw string's userinfo segment for the `***`
// placeholder. The check must run on the raw bytes: url.Userinfo.String()
// percent-escapes the asterisks (`%2A%2A%2A`), so the parsed form never
// equals the mask (settings/recon_proxy.go hit the same trap).
func hasUserinfoMask(raw string) bool {
	i := strings.Index(raw, "://")
	if i < 0 {
		return false
	}
	authority := raw[i+3:]
	if end := strings.IndexAny(authority, "/?#"); end >= 0 {
		authority = authority[:end]
	}
	at := strings.LastIndex(authority, "@")
	return at >= 0 && strings.Contains(authority[:at], "***")
}
