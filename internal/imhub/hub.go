package imhub

// hub.go IM 双向网关的业务层：平台循环只负责收发，入站消息在这里按
// platform+chatID 找到项目，然后走 4zrcin 的控制台助手回合；回复与草案提示
// 经平台适配器发回。草案确认与派发仍留在 web 控制台，IM 里不执行。
//
// 协议适配器改编自 github.com/c1ayooo/4zreco/internal/imhub（AGPL-3.0），
// 会话/任务/PostgreSQL 依赖全部换成这里的实例级项目绑定与助手回合接口。

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/c1ayooo/4znotify/notify"
)

// TurnResult 是一次助手回合的可回传部分：助手说过的文字与新登记的草案数。
// 草案只是建议，操作员的显式确认在 web 侧完成。
type TurnResult struct {
	Reply    string
	DraftIDs []string
}

type TurnFunc func(projectID, text string) (TurnResult, error)

type ProjectOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Hub struct {
	ctx      context.Context
	store    *notify.Store
	turn     TurnFunc
	projects func() []ProjectOption

	mu      sync.Mutex
	cancels map[string]context.CancelFunc

	statusMu sync.RWMutex
	status   map[string]string

	offsetMu   sync.Mutex
	offsetPath string

	// send 是测试替身：真实运行走各平台适配器，测试用它记录回执与回复。
	send func(platform, chatID, text string) error
}

// SetSender 仅供测试注入假适配器；真实实例不调用，nil 时走平台实现。
func (h *Hub) SetSender(fn func(platform, chatID, text string) error) { h.send = fn }

func New(ctx context.Context, store *notify.Store, turn TurnFunc, projects func() []ProjectOption, dataDir string) *Hub {
	return &Hub{
		ctx: ctx, store: store, turn: turn, projects: projects,
		cancels: map[string]context.CancelFunc{},
		status: map[string]string{},
		offsetPath: filepath.Join(dataDir, "im-telegram-offsets.json"),
	}
}

// LoadConfig 给出实际生效的配置：飞书未单独配置时沿用通知通道的凭证。
func (h *Hub) LoadConfig() Config { return LoadEffective(h.store) }

func (h *Hub) Start() { h.ApplyConfig() }

// ApplyConfig 按当前配置对齐各平台循环：凭据/开关变化即停旧起新。
// 企业微信没有常驻循环（入站走回调），这里只记状态。
func (h *Hub) ApplyConfig() {
	cfg := h.LoadConfig()
	want := map[string]bool{}
	if cfg.Feishu.Enabled && cfg.Feishu.AppID != "" && cfg.Feishu.AppSecret != "" {
		want["feishu"] = true
	}
	if cfg.Dingtalk.Enabled && cfg.Dingtalk.ClientID != "" && cfg.Dingtalk.ClientSecret != "" {
		want["dingtalk"] = true
	}
	if cfg.Telegram.Enabled && cfg.Telegram.BotToken != "" {
		want["telegram"] = true
	}

	type spawn struct{ platform string; ctx context.Context }
	var starts []spawn
	h.mu.Lock()
	if h.cancels == nil {
		h.cancels = map[string]context.CancelFunc{}
	}
	for platform, cancel := range h.cancels {
		if want[platform] {
			continue
		}
		cancel()
		delete(h.cancels, platform)
		h.setStatus(platform, "已停用")
	}
	for platform := range want {
		if _, running := h.cancels[platform]; running {
			continue
		}
		ctx, cancel := context.WithCancel(h.ctx)
		h.cancels[platform] = cancel
		starts = append(starts, spawn{platform: platform, ctx: ctx})
	}
	h.mu.Unlock()

	for _, s := range starts {
		h.setStatus(s.platform, "连接中")
		go func(platform string, ctx context.Context) {
			defer h.setStatus(platform, "已断开")
			switch platform {
			case "feishu":
				h.imFeishuLoop(ctx, cfg)
			case "dingtalk":
				h.imDingtalkLoop(ctx, cfg)
			case "telegram":
				h.imTelegramLoop(ctx, cfg)
			}
		}(s.platform, s.ctx)
	}
	if cfg.Wecom.Enabled {
		h.setStatus("wecom", "等待回调")
	} else {
		h.setStatus("wecom", "已停用")
	}
}

func (h *Hub) setStatus(platform, state string) {
	h.statusMu.Lock()
	h.status[platform] = state
	h.statusMu.Unlock()
}

func (h *Hub) Status() map[string]string {
	h.statusMu.RLock()
	defer h.statusMu.RUnlock()
	out := make(map[string]string, len(h.status))
	for k, v := range h.status {
		out[k] = v
	}
	return out
}

// SetConfig 合并表单值、落盘并热重启各平台循环。返回的是回显 payload。
// 合并必须基于持久化的 im_bot 原值，而不是 LoadConfig 的生效视图：否则
// 从通知通道派生的飞书 app_id 会被写回 im_bot，通道后续改动就不再生效。
func (h *Hub) SetConfig(in map[string]any) (map[string]any, error) {
	cfg := Load(h.store).Apply(in)
	for key, id := range cfg.Bindings {
		if !h.knownProject(id) {
			return nil, fmt.Errorf("聊天 %s 绑定了不存在的项目的 id：%s", key, id)
		}
	}
	if err := Save(h.store, cfg); err != nil {
		return nil, err
	}
	h.ApplyConfig()
	payload := h.LoadConfig().Payload(h.baseURL())
	payload["status"] = h.Status()
	payload["projects"] = h.projectOptions()
	return payload, nil
}

func (h *Hub) baseURL() string {
	if h.store == nil {
		return ""
	}
	return h.store.View().BaseURL
}

func (h *Hub) knownProject(id string) bool {
	for _, p := range h.projectOptions() {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (h *Hub) projectOptions() []ProjectOption {
	if h.projects == nil {
		return []ProjectOption{}
	}
	return h.projects()
}

// Payload 一次拉全：配置回显 + 连接状态 + 可绑定项目。
func (h *Hub) Payload() map[string]any {
	payload := h.LoadConfig().Payload(h.baseURL())
	payload["status"] = h.Status()
	payload["projects"] = h.projectOptions()
	return payload
}

func (h *Hub) binding(platform, chatID string) string {
	return h.LoadConfig().Bindings[ChatKey(platform, chatID)]
}

// HandleText 是所有平台入站文本的统一入口。斜杠命令即时回执；其它文本
// 走控制台助手回合，回复里说明草案要在 web 确认后才会派发。
func (h *Hub) HandleText(platform, chatID, userID, msgID, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if reply, ok := h.handleCommand(platform, chatID, text); ok {
		h.Reply(platform, chatID, reply)
		return
	}
	projectID := h.binding(platform, chatID)
	if projectID == "" {
		h.Reply(platform, chatID, "这个聊天还没绑定项目。发 /project 查看可绑定项目，再发 /project <项目 id> 绑定。")
		return
	}
	h.Reply(platform, chatID, "收到，正在处理…")
	if h.turn == nil {
		h.Reply(platform, chatID, "助手回合不可用：本实例没有配置模型。")
		return
	}
	result, err := h.turn(projectID, text)
	if err != nil {
		h.Reply(platform, chatID, "处理失败："+err.Error())
		return
	}
	reply := strings.TrimSpace(result.Reply)
	if reply == "" {
		reply = "助手这轮没有给出文字回复；请到 web 控制台查看运行日志。"
	}
	if len(result.DraftIDs) > 0 {
		reply += fmt.Sprintf("\n\n已登记 %d 条意图草案；需要在 web 控制台逐条确认后才会派发。", len(result.DraftIDs))
	}
	h.Reply(platform, chatID, reply)
}

func (h *Hub) handleCommand(platform, chatID, text string) (string, bool) {
	fields := strings.Fields(text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return "", false
	}
	cmd := strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	switch cmd {
	case "help":
		return "可用指令：\n/project — 查看当前绑定与项目列表\n/project <项目 id> — 绑定本聊天到项目\n/project off — 解绑\n其它文字直接发给助手，回复和建议草案都回到这里；确认派发在 web 控制台。", true
	case "project":
		return h.projectCommand(platform, chatID, fields[1:]), true
	default:
		return "", false
	}
}

func (h *Hub) projectCommand(platform, chatID string, args []string) string {
	key := ChatKey(platform, chatID)
	cfg := h.LoadConfig()
	if len(args) == 0 {
		var b strings.Builder
		if id := cfg.Bindings[key]; id != "" {
			b.WriteString("当前绑定：" + id + "\n")
		} else {
			b.WriteString("当前未绑定项目。\n")
		}
		options := h.projectOptions()
		if len(options) == 0 {
			b.WriteString("实例里还没有项目。")
			return b.String()
		}
		b.WriteString("可绑定项目：\n")
		for _, p := range options {
			b.WriteString(fmt.Sprintf("- %s（%s）\n", p.ID, p.Name))
		}
		b.WriteString("/project <项目 id> 绑定；/project off 解绑。")
		return b.String()
	}
	next := cfg.Bindings
	if next == nil {
		next = map[string]string{}
	}
	if args[0] == "off" {
		delete(next, key)
	} else {
		id := args[0]
		if !h.knownProject(id) {
			return "没有这个项目的 id：" + id + "。发 /project 查看列表。"
		}
		next[key] = id
	}
	cfg.Bindings = next
	if err := Save(h.store, cfg); err != nil {
		return "绑定保存失败：" + err.Error()
	}
	if args[0] == "off" {
		return "已解绑，本聊天的后续消息不再发给助手。"
	}
	return "已绑定项目：" + args[0]
}

// Reply 把文本发回聊天；发送失败只记日志，IM 侧由人自己重发。
func (h *Hub) Reply(platform, chatID, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if err := h.Send(platform, chatID, text); err != nil {
		log.Printf("[im %s/%s] 发送失败：%v", platform, chatID, err)
	}
}

// Send 供测试发送与配置页「测试发送」直接调用，错误原样返回。
func (h *Hub) Send(platform, chatID, text string) error {
	if h.send != nil {
		return h.send(platform, chatID, text)
	}
	cfg := h.LoadConfig()
	ctx := context.Background()
	switch platform {
	case "telegram":
		return h.imTelegramSend(ctx, cfg, chatID, text)
	case "feishu":
		return h.imFeishuSend(ctx, cfg, chatID, text)
	case "dingtalk":
		return h.imDingtalkSend(ctx, cfg, chatID, text)
	case "wecom":
		return h.imWecomSend(ctx, cfg, chatID, text)
	default:
		return fmt.Errorf("未知 IM 平台：%s", platform)
	}
}

// Telegram 的 update offset 落在实例数据目录，不进 notify.json（它是运行态游标，
// 不是配置）；重启最多重放一个轮询窗口，重复的 update id 不会产生新回合。
func (h *Hub) loadTelegramOffset(fp string) int64 {
	if fp == "" {
		return 0
	}
	h.offsetMu.Lock()
	defer h.offsetMu.Unlock()
	raw, err := os.ReadFile(h.offsetPath)
	if err != nil {
		return 0
	}
	var m map[string]int64
	if json.Unmarshal(raw, &m) != nil {
		return 0
	}
	return m[fp]
}

func (h *Hub) saveTelegramOffset(fp string, offset int64) {
	if fp == "" {
		return
	}
	h.offsetMu.Lock()
	defer h.offsetMu.Unlock()
	m := map[string]int64{}
	if raw, err := os.ReadFile(h.offsetPath); err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	m[fp] = offset
	raw, err := json.Marshal(m)
	if err != nil {
		return
	}
	if err := os.WriteFile(h.offsetPath, raw, 0o600); err != nil {
		log.Printf("[im telegram] 保存轮询游标失败：%v", err)
	}
}
