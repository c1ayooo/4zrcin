// Route is the operator's multi-account chain for the single model connection
// the runtime sees. One Connection per vendor (base URL, protocol, model,
// limits), many Keys per connection; the flat Keys slice is the rotation chain
// — its order is the failover order, and the keys of one connection must stay
// contiguous so the console can group them by vendor.
//
// The route lives in the shell's own settings.json only. The harness file keeps
// the one write it always had: the active entry's connection fields, rewritten
// by the existing Save(File{Model}) with the projection of the current key
// (Project). Rotation state (cooldowns) lives in the caller, not here: this
// file is the operator's declared data plus pure projections.

package settings

import (
	"fmt"
	"net/url"
	"strings"
)

// Route is the operator-declared account chain. A nil Route in File means "no
// route": every code path must behave exactly as before.
type Route struct {
	Connections []Connection `json:"connections"`
	Keys        []Key        `json:"keys"`
	// Pinned is a key id the operator switched to by hand. Empty = automatic.
	// A pinned key still cools down like any other on failure (availability
	// beats pinning), and the pin stays until the operator clears it.
	Pinned string `json:"pinned,omitempty"`
	// StrictPin makes the manual selection exclusive: failures cool the pinned
	// key but never walk to the next one — a credential rejection pauses the
	// project exactly as the single-key path does. Only meaningful together
	// with Pinned; the pin itself recovers via its cooldown probe and the
	// switch back is automatic.
	StrictPin bool `json:"strict_pin,omitempty"`
}

// Connection is one vendor: everything about the endpoint except credentials.
type Connection struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	BaseURL       string `json:"base_url"`
	Provider      string `json:"provider,omitempty"` // openai | anthropic; empty = engine infers
	Model         string `json:"model"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

// Key is one account on a connection. The secret is stored plaintext in
// settings.json (0600) like the single legacy key; API views only ever see
// KeyHint.
type Key struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connection_id"`
	Label        string `json:"label"`
	APIKey       string `json:"api_key,omitempty"` // write-only; empty on save = keep stored
	Disabled     bool   `json:"disabled,omitempty"`
}

// allowedProviders 是路由自己的取值规则：openai / anthropic（引擎支持的两种
// 线上协议）或留空由引擎按地址推断。引擎在保存时仍会整包校验，这里只是把
// 明显不接受的值提前挡在写入前。
var allowedProviders = map[string]bool{"": true, "openai": true, "anthropic": true}

// Validate rejects shapes the route code cannot honour, before anything is
// written. One message naming the broken invariant per problem, first problem
// wins: the caller rejects the whole document.
func (r Route) Validate() error {
	connIDs := map[string]bool{}
	connLabels := map[string]bool{}
	usableConnections := map[string]bool{}
	for i := range r.Connections {
		c := &r.Connections[i]
		if strings.TrimSpace(c.ID) == "" {
			return fmt.Errorf("连接缺 id")
		}
		if connIDs[c.ID] {
			return fmt.Errorf("连接 id 重复：%s", c.ID)
		}
		connIDs[c.ID] = true
		if strings.TrimSpace(c.Label) == "" {
			return fmt.Errorf("连接 %s 缺名称", c.ID)
		}
		if connLabels[c.Label] {
			return fmt.Errorf("连接名称重复：%s", c.Label)
		}
		connLabels[c.Label] = true
		if !allowedProviders[c.Provider] {
			return fmt.Errorf("连接 %s 协议只支持 openai / anthropic 或留空：%q", c.ID, c.Provider)
		}
		if c.ContextWindow < 0 || c.MaxTokens < 0 {
			return fmt.Errorf("连接 %s 的 context_window / max_tokens 不能为负", c.ID)
		}
		usableConnections[c.ID] = !c.Disabled
		if !c.Disabled {
			if err := (Model{BaseURL: c.BaseURL}).validateBaseURL(); err != nil {
				return fmt.Errorf("连接 %s %w", c.ID, err)
			}
			if strings.TrimSpace(c.Model) == "" {
				return fmt.Errorf("连接 %s 缺模型名称", c.ID)
			}
		}
	}

	if len(r.Keys) == 0 {
		return fmt.Errorf("路由至少一个号")
	}
	keyIDs := map[string]bool{}
	seenConn := ""
	seenConns := map[string]bool{}
	usableKeys := 0
	for i := range r.Keys {
		k := &r.Keys[i]
		if strings.TrimSpace(k.ID) == "" {
			return fmt.Errorf("号缺 id")
		}
		if keyIDs[k.ID] {
			return fmt.Errorf("号 id 重复：%s", k.ID)
		}
		keyIDs[k.ID] = true
		if !connIDs[k.ConnectionID] {
			return fmt.Errorf("号 %s 指向未知连接：%s", k.ID, k.ConnectionID)
		}
		// Chain contiguity: the keys of one connection form one block, so the
		// console can group by vendor. A second block for the same connection
		// would make the chain order ambiguous.
		if k.ConnectionID != seenConn {
			if seenConns[k.ConnectionID] {
				return fmt.Errorf("同一连接的号在链上必须连续：%s 被拆开了", k.ConnectionID)
			}
			seenConns[k.ConnectionID] = true
			seenConn = k.ConnectionID
		}
		if strings.TrimSpace(k.Label) == "" {
			return fmt.Errorf("号 %s 缺名称", k.ID)
		}
		usable := !k.Disabled && usableConnections[k.ConnectionID]
		if usable {
			usableKeys++
		}
	}
	if usableKeys == 0 {
		return fmt.Errorf("路由至少一个可用号（未停用且连接未停用）")
	}

	// Secrets: pairwise-distinct among enabled keys of the same connection
	// (the same vendor twice with one key would silently mask the other's
	// cooldown); cross-connection repeats are fine.
	keyLabels := map[string]bool{}
	type secretKey struct{ conn, secret string }
	secrets := map[secretKey]string{}
	for i := range r.Keys {
		k := &r.Keys[i]
		labelKey := k.ConnectionID + "\x00" + strings.TrimSpace(k.Label)
		if keyLabels[labelKey] {
			return fmt.Errorf("同一连接下号的名称重复：%s", k.Label)
		}
		keyLabels[labelKey] = true
		if k.Disabled {
			continue
		}
		secret := strings.TrimSpace(k.APIKey)
		if secret == "" {
			return fmt.Errorf("号 %s（%s）必须带 Key；修改已有号请留空以保留已存的值", k.Label, k.ID)
		}
		if k.APIKey != secret {
			return fmt.Errorf("号 %s 的 Key 前后不能有空白", k.ID)
		}
		other, dup := secrets[secretKey{k.ConnectionID, secret}]
		if dup {
			return fmt.Errorf("同一连接下两个号的 Key 相同：%s 与 %s", other, k.Label)
		}
		secrets[secretKey{k.ConnectionID, secret}] = k.Label
	}

	if r.Pinned != "" {
		pinned, ok := r.Key(r.Pinned)
		if !ok {
			return fmt.Errorf("pinned 指向未知号：%s", r.Pinned)
		}
		if pinned.Disabled || !usableConnections[pinned.ConnectionID] {
			return fmt.Errorf("pinned 指向的号不可用：%s", r.Pinned)
		}
	} else if r.StrictPin {
		return fmt.Errorf("strict_pin 只在手动指定号时有意义：先设置 pinned")
	}
	return nil
}

// Key returns a copy of the key with the given id.
func (r Route) Key(id string) (Key, bool) {
	for i := range r.Keys {
		if r.Keys[i].ID == id {
			return r.Keys[i], true
		}
	}
	return Key{}, false
}

// Connection returns a copy of the connection with the given id.
func (r Route) Connection(id string) (Connection, bool) {
	for i := range r.Connections {
		if r.Connections[i].ID == id {
			return r.Connections[i], true
		}
	}
	return Connection{}, false
}

// Project renders one key into the single model connection the runtime sees:
// the owning connection's fields plus the key's secret. Keys and connections
// that are disabled cannot be projected — the caller only ever projects the
// key it selected, and selection skips disabled entries.
func (r Route) Project(keyID string) (Model, error) {
	k, ok := r.Key(keyID)
	if !ok {
		return Model{}, fmt.Errorf("路由中没有号：%s", keyID)
	}
	if k.Disabled {
		return Model{}, fmt.Errorf("号 %s 已停用", k.Label)
	}
	c, ok := r.Connection(k.ConnectionID)
	if !ok {
		return Model{}, fmt.Errorf("号 %s 指向未知连接：%s", k.Label, k.ConnectionID)
	}
	if c.Disabled {
		return Model{}, fmt.Errorf("连接 %s 已停用", c.Label)
	}
	return Model{
		BaseURL:       c.BaseURL,
		APIKey:        k.APIKey,
		Model:         c.Model,
		Provider:      c.Provider,
		ContextWindow: c.ContextWindow,
		MaxTokens:     c.MaxTokens,
	}, nil
}

// UsableKeyIDs lists the chain ids that selection may pick: key enabled and
// its connection enabled, in chain order.
func (r Route) UsableKeyIDs() []string {
	out := make([]string, 0, len(r.Keys))
	for i := range r.Keys {
		k := &r.Keys[i]
		if k.Disabled {
			continue
		}
		if c, ok := r.Connection(k.ConnectionID); !ok || c.Disabled {
			continue
		}
		out = append(out, k.ID)
	}
	return out
}

// KeyHint is the display form of a secret: last four characters. Empty for an
// empty secret. It is the only form of a key that ever crosses the API.
func KeyHint(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	if len(secret) <= 4 {
		return "····" // 太短的 Key 掩不出后四位：整体不回显
	}
	return "····" + secret[len(secret)-4:]
}

// validateBaseURL is Model.Validate's address check, factored so Route can
// name the connection in its error.
func (m Model) validateBaseURL() error {
	if strings.TrimSpace(m.BaseURL) == "" {
		return fmt.Errorf("base_url 不能为空")
	}
	u, err := url.Parse(m.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("base_url 不是合法地址：%q", m.BaseURL)
	}
	return nil
}
