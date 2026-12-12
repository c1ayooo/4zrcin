package imhub

// config.go IM 双向网关的实例级配置。配置跟通知通道一起落在 data/notify.json
// 的 im_bot 段里（4znotify/notify.File.IMBot 只透传原始 JSON），读回只给
// *_set 布尔，不把明文凭据交给前端。

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/c1ayooo/4znotify/notify"
)

// SecretMask 是回显掩码：表单里保留这个值表示「不改服务端原值」，空串表示清除。
const SecretMask = "***"

// WecomCallbackPath 是企业微信回调端点：宿主注册路由与配置回显共用。
const WecomCallbackPath = "/api/im/wecom/callback"

type FeishuConfig struct {
	Enabled   bool   `json:"enabled"`
	AppID     string `json:"app_id,omitempty"`
	AppSecret string `json:"app_secret,omitempty"`
}

type DingtalkConfig struct {
	Enabled      bool   `json:"enabled"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
}

type TelegramConfig struct {
	Enabled  bool   `json:"enabled"`
	BotToken string `json:"bot_token,omitempty"`
	Proxy    string `json:"proxy,omitempty"`
}

type WecomConfig struct {
	Enabled        bool   `json:"enabled"`
	CorpID         string `json:"corp_id,omitempty"`
	CorpSecret     string `json:"corp_secret,omitempty"`
	AgentID        int64  `json:"agent_id,omitempty"`
	CallbackToken  string `json:"callback_token,omitempty"`
	EncodingAESKey string `json:"encoding_aes_key,omitempty"`
}

type Config struct {
	Feishu   FeishuConfig   `json:"feishu"`
	Dingtalk DingtalkConfig `json:"dingtalk"`
	Telegram TelegramConfig `json:"telegram"`
	Wecom    WecomConfig    `json:"wecom"`
	// Bindings 的键是 platform+":"+chatID，值是项目 id。一个 IM 聊天固定一个项目。
	Bindings map[string]string `json:"bindings,omitempty"`
}

func ChatKey(platform, chatID string) string { return platform + ":" + chatID }

func Load(store *notify.Store) Config {
	cfg := Config{Bindings: map[string]string{}}
	if store == nil {
		return cfg
	}
	raw := store.View().IMBot
	if len(raw) == 0 {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		// 半截配置按零值回落，不阻断通知设置的其它部分。
		return Config{Bindings: map[string]string{}}
	}
	if cfg.Bindings == nil {
		cfg.Bindings = map[string]string{}
	}
	return cfg
}

func Save(store *notify.Store, cfg Config) error {
	if store == nil {
		return fmt.Errorf("IM 配置不可用：notify.json 未打开")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	f := store.View()
	f.IMBot = raw
	return store.Save(f)
}

// Payload 给 API 的回显形态：凭据只给 *_set，项目列表由宿主补进 map。
func (c Config) Payload(baseURL string) map[string]any {
	callback := strings.TrimRight(baseURL, "/") + WecomCallbackPath
	return map[string]any{
		"feishu": map[string]any{
			"enabled": c.Feishu.Enabled, "app_id": c.Feishu.AppID,
			"app_secret_set": c.Feishu.AppSecret != "",
		},
		"dingtalk": map[string]any{
			"enabled": c.Dingtalk.Enabled, "client_id": c.Dingtalk.ClientID,
			"client_secret_set": c.Dingtalk.ClientSecret != "",
		},
		"telegram": map[string]any{
			"enabled": c.Telegram.Enabled, "proxy": c.Telegram.Proxy,
			"bot_token_set": c.Telegram.BotToken != "",
		},
		"wecom": map[string]any{
			"enabled": c.Wecom.Enabled, "corp_id": c.Wecom.CorpID,
			"agent_id": c.Wecom.AgentID,
			"callback_token_set": c.Wecom.CallbackToken != "",
			"encoding_aes_key_set": c.Wecom.EncodingAESKey != "",
			"callback_url": callback,
		},
		"bindings": c.Bindings,
	}
}

func boolField(in map[string]any, key string, current bool) bool {
	if v, ok := in[key]; ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return current
}

func stringField(in map[string]any, key string, current string, secret bool) string {
	v, ok := in[key]
	if !ok {
		return current
	}
	s, ok := v.(string)
	if !ok {
		return current
	}
	if secret && s == SecretMask {
		return current
	}
	return strings.TrimSpace(s)
}

func int64Field(in map[string]any, key string, current int64) int64 {
	if v, ok := in[key]; ok {
		switch n := v.(type) {
		case float64:
			return int64(n)
		case int64:
			return n
		}
	}
	return current
}

// Apply 把表单值合并进存量配置；掩码保留原凭据，空串清除。绑定表整份替换，
// 由调用方先用项目索引校验过每个 id。未知平台键不解释也不落盘。
func (c Config) Apply(in map[string]any) Config {
	out := c
	if out.Bindings == nil {
		out.Bindings = map[string]string{}
	}
	for section, fields := range map[string]map[string]any{
		"feishu":   asMap(in["feishu"]),
		"dingtalk": asMap(in["dingtalk"]),
		"telegram": asMap(in["telegram"]),
		"wecom":    asMap(in["wecom"]),
	} {
		switch section {
		case "feishu":
			out.Feishu.Enabled = boolField(fields, "enabled", out.Feishu.Enabled)
			out.Feishu.AppID = stringField(fields, "app_id", out.Feishu.AppID, false)
			out.Feishu.AppSecret = stringField(fields, "app_secret", out.Feishu.AppSecret, true)
		case "dingtalk":
			out.Dingtalk.Enabled = boolField(fields, "enabled", out.Dingtalk.Enabled)
			out.Dingtalk.ClientID = stringField(fields, "client_id", out.Dingtalk.ClientID, false)
			out.Dingtalk.ClientSecret = stringField(fields, "client_secret", out.Dingtalk.ClientSecret, true)
		case "telegram":
			out.Telegram.Enabled = boolField(fields, "enabled", out.Telegram.Enabled)
			out.Telegram.BotToken = stringField(fields, "bot_token", out.Telegram.BotToken, true)
			out.Telegram.Proxy = stringField(fields, "proxy", out.Telegram.Proxy, false)
		case "wecom":
			out.Wecom.Enabled = boolField(fields, "enabled", out.Wecom.Enabled)
			out.Wecom.CorpID = stringField(fields, "corp_id", out.Wecom.CorpID, false)
			out.Wecom.CorpSecret = stringField(fields, "corp_secret", out.Wecom.CorpSecret, true)
			out.Wecom.AgentID = int64Field(fields, "agent_id", out.Wecom.AgentID)
			out.Wecom.CallbackToken = stringField(fields, "callback_token", out.Wecom.CallbackToken, true)
			out.Wecom.EncodingAESKey = stringField(fields, "encoding_aes_key", out.Wecom.EncodingAESKey, true)
		}
	}
	if raw, ok := in["bindings"]; ok {
		out.Bindings = map[string]string{}
		for key, value := range asMap(raw) {
			if s, ok := value.(string); ok && s != "" {
				out.Bindings[key] = s
			}
		}
	}
	return out
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}
