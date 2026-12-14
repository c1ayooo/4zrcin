package main

// 自动报告的触发与推送编排（docs/notify.md「自动报告」）。
//
// 两条触发线都汇到同一个发布流程：
//   - 漏洞入库（recordVuln 首次申报）：项目的 auto_report 开着，且该漏洞达到
//     可接收报告通道的级别门槛 → 单漏洞报告运行（内核报告体例，只写这一条）；
//   - 目标达成（decider Settled → AutoPause）：发出 project_completed 事件后，
//     项目开了 auto_report 就启动整项目报告运行。
//
// 报告落盘（Generator.OnAutoReady）后：读 index.md → feishudoc 发布到该通道
// 配置的知识库（按项目分节点）→ 直接用通道实现推一张带 wiki 链接的卡片。
// 卡片不经投递引擎——链接因通道配置而异，引擎的事件快照不携带 URL；发布
// 失败按与引擎一致的退避重试 3 次，仍失败留一条 attention_required 让操作员
// 看得到。
//
// 生成决定在项目（报告页的开关），通道只提供目的地与级别门槛：一个项目要不要
// 自动出稿，不该藏在某条通知通道的配置里。通道能不能接报告由能力决定——飞书
// 应用模式要配好知识库空间，群机器人实现 notify.AutoReporter。
//
// 本文件不做准入判断：能不能发由通道配置（保存时的活体权限检查）决定，
// 这里只负责把「报告已生成」翻译成「知识库里有、飞书里有」。
//
// 两个触发点分别在下一条事实的 store 钩子和 decider 的达成回调里，等生成器
// 空闲的退避重试会占着它们几分钟：两条触发线都把启动交给独立 goroutine。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/c1ayooo/4znotify/feishudoc"
	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/report"
)

// autoReportChannel 返回第一个能接收报告的已启用通道：飞书应用模式要有知识库
// 空间（wiki_space），群机器人要实现 notify.AutoReporter。多个通道都满足时只
// 取第一个：报告运行耗模型，多通道重复出稿没有意义；要发给不同知识库，让它们
// 共享同一份报告是后续的配置问题，不是编排问题。
func (h *hub) autoReportChannel(snap notify.Snapshot) (notify.ChannelConfig, bool) {
	if h.notifyStore == nil {
		return notify.ChannelConfig{}, false
	}
	for _, c := range h.notifyStore.EnabledChannels() {
		if !autoReportCapable(c) {
			continue
		}
		if notify.Match(c.Filter(), snap) {
			return c, true
		}
	}
	return notify.ChannelConfig{}, false
}

// autoReportCapable 判断通道有没有投递整份报告的能力。飞书只有应用模式能写
// 知识库，且必须有空间名；群机器人以 AutoReporter 接口声明能力（钉钉/企微
// 拆条直投）。只推通知、不接报告的通道不在此列。
func autoReportCapable(c notify.ChannelConfig) bool {
	if c.Kind == notify.KindFeishu {
		return isFeishuAppChannel(c.Config) && wikiSpace(c.Config) != ""
	}
	ch, ok := notify.Get(c.Kind)
	if !ok {
		return false
	}
	_, ok = ch.(notify.AutoReporter)
	return ok
}

// maybeAutoVulnReport 在漏洞首次申报时启动单漏洞报告运行。项目的 auto_report
// 是生成决定；触发门槛（级别）与通知 fan-out 用同一套 Match，两处的口径永远
// 一致。没有能接收报告的通道就没有门槛可言，不出单漏洞稿。项目还没登记运行
// 时（启动回填走到的就是这条路）没有生成器可用，也不出稿。
func (h *hub) maybeAutoVulnReport(p *project.Project, factID, severity string) {
	if h.notifier == nil || !p.AutoReportOn() {
		return
	}
	k := h.kit(p.ID)
	if k == nil || k.srv == nil || k.srv.Reports == nil {
		return
	}
	if _, ok := h.autoReportChannel(notify.Snapshot{
		Kind: notify.EventVulnRecorded, ProjectID: p.ID, Severity: severity,
	}); !ok {
		return
	}
	srv := k.srv
	start := func() error {
		_, err := srv.Reports.StartAuto(context.Background(), factID, func(err error) {
			log.Printf("project %s: 单漏洞自动报告 %s 生成失败：%v", p.ID, factID, err)
			h.notifier.Emit(notify.EventAttentionRequired, factID, p.ID,
				"自动报告未生成", "漏洞 "+factID+" 触发了自动报告，但报告运行失败："+err.Error(), "")
		})
		return err
	}
	// 生成器一次只跑一份报告：撞上别的报告在跑（比如操作员手动出的稿）就
	// 等它，不为这次触发排内部队列。非 busy 的失败立刻上报。
	go h.startAutoReportWithRetry(p.ID, "单漏洞报告 "+factID, start)
}

// startAutoReportWithRetry 对 ErrBusy（生成器互斥）做有限退避重试：占着生成
// 器的运行少则几秒（取消收尾）多则几分钟（模型在写），30 秒一档等它。重试
// 耗尽仍 busy 才留 attention_required——漏洞已达标、目标已达成这两个事实
// 不会消失，失败必须可见，但不该因几秒的互斥窗口就放弃出稿。它只被独立
// goroutine 调用。
func (h *hub) startAutoReportWithRetry(projectID, label string, start func() error) {
	const attempts = 20
	for i := 0; i < attempts; i++ {
		if i > 0 {
			time.Sleep(30 * time.Second)
		}
		err := start()
		if err == nil {
			return
		}
		if !errors.Is(err, report.ErrBusy) {
			log.Printf("project %s: %s 未启动：%v", projectID, label, err)
			h.notifier.Emit(notify.EventAttentionRequired, projectID, projectID,
				"自动报告未启动", label+" 启动失败："+err.Error(), "")
			return
		}
		log.Printf("project %s: %s 暂不能启动（生成器占用，第 %d/%d 次等待）", projectID, label, i+1, attempts)
	}
	log.Printf("project %s: %s 等待生成器空闲超时，放弃", projectID, label)
	h.notifier.Emit(notify.EventAttentionRequired, projectID, projectID,
		"自动报告未启动", label+" 等待报告生成器空闲超时，未出稿；可在报告页手动生成。", "")
}

// onProjectCompleted 在目标全部达成、项目自动暂停的时点调用：发出
// project_completed 事件，项目开着 auto_report 时再启动整项目报告运行。
func (h *hub) onProjectCompleted(p *project.Project, srv *api.Server) {
	if h.notifier == nil {
		return
	}
	h.notifier.Emit(notify.EventProjectCompleted, p.ID, p.ID,
		"项目目标达成", p.Name+"：全部目标已达成，项目已自动暂停", "")
	if srv == nil || srv.Reports == nil || !p.AutoReportOn() {
		return
	}
	if _, ok := h.autoReportChannel(notify.Snapshot{Kind: notify.EventProjectCompleted, ProjectID: p.ID}); !ok {
		return
	}
	start := func() error {
		_, err := srv.Reports.StartAuto(context.Background(), "", func(err error) {
			log.Printf("project %s: 整项目自动报告生成失败：%v", p.ID, err)
			h.notifier.Emit(notify.EventAttentionRequired, p.ID, p.ID,
				"自动报告未生成", "项目 "+p.Name+" 目标达成后的自动报告运行失败："+err.Error(), "")
		})
		return err
	}
	go h.startAutoReportWithRetry(p.ID, "完成报告 "+p.Name, start)
}

// publishAutoReady 是 Generator.OnAutoReady：报告落盘后把发布流程放到独立
// goroutine——知识库上传与卡片推送不该占着生成器的互斥锁。factID 是这次运行
// 写的那条漏洞，空表示整项目报告。通道按触发这次运行的事件类型选：单漏洞稿
// 去勾了漏洞事件的通道，整项目稿去勾了达成事件的通道，与触发时的口径一致。
func (h *hub) publishAutoReady(p *project.Project, gen *report.Generator, meta report.Meta, factID string) {
	if h.notifier == nil {
		return
	}
	kind := notify.EventProjectCompleted
	if factID != "" {
		kind = notify.EventVulnRecorded
	}
	ch, ok := h.autoReportChannel(notify.Snapshot{Kind: kind, ProjectID: p.ID})
	if !ok {
		log.Printf("project %s: 自动报告 %s 已生成，但没有能接收报告的已启用通道，未推送", p.ID, meta.ID)
		return
	}
	go h.publishReport(p, gen, meta, factID, ch)
}

// publishReport 读报告正文，发布到知识库并推卡片，按引擎同款退避重试。
func (h *hub) publishReport(p *project.Project, gen *report.Generator, meta report.Meta, factID string, ch notify.ChannelConfig) {
	dir := gen.Dir(meta.ID)
	raw, err := os.ReadFile(filepath.Join(dir, report.IndexFile))
	if err != nil {
		log.Printf("project %s: 自动报告 %s 缺正文，无法推送：%v", p.ID, meta.ID, err)
		return
	}
	title := reportTitle(dir, p, factID)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// 投递形态按通道分派：飞书写知识库推链接卡片；AutoReporter 渠道
	// （钉钉/企微）正文拆条直投群，没有链接可言。
	if ch.Kind != notify.KindFeishu {
		ar, ok := notify.Get(ch.Kind)
		if !ok {
			return
		}
		pub, ok := ar.(notify.AutoReporter)
		if !ok {
			// 保存路径已拦截，这里是防御：配置被手改坏时的失败要可见。
			log.Printf("project %s: 通道 %s 不支持自动报告，报告 %s 未投递", p.ID, ch.Kind, meta.ID)
			return
		}
		var perr error
		for attempt, delay := range []time.Duration{0, time.Second, 5 * time.Second, 30 * time.Second} {
			if delay > 0 {
				time.Sleep(delay)
			}
			if perr = pub.PublishReport(ctx, ch.Config, p.Name, title, string(raw)); perr == nil {
				return
			}
			if attempt == 3 {
				break
			}
			log.Printf("project %s: 自动报告 %s 投递失败（第 %d 次），将重试：%v", p.ID, meta.ID, attempt+1, perr)
		}
		log.Printf("project %s: 自动报告 %s 投递失败，已放弃：%v", p.ID, meta.ID, perr)
		h.notifier.Emit(notify.EventAttentionRequired, meta.ID, p.ID,
			"报告推送失败", title+" 已生成但投递到 "+ch.Name+" 失败："+perr.Error(), "")
		return
	}

	var link string
	for attempt, delay := range []time.Duration{0, time.Second, 5 * time.Second, 30 * time.Second} {
		if delay > 0 {
			time.Sleep(delay)
		}
		if link, err = feishudoc.Publish(ctx, ch.Config, p.Name, title, string(raw), ""); err == nil {
			break
		}
		if attempt == 3 {
			break
		}
		log.Printf("project %s: 自动报告 %s 发布失败（第 %d 次），将重试：%v", p.ID, meta.ID, attempt+1, err)
	}
	if err != nil {
		log.Printf("project %s: 自动报告 %s 发布失败，已放弃：%v", p.ID, meta.ID, err)
		h.notifier.Emit(notify.EventAttentionRequired, meta.ID, p.ID,
			"报告推送失败", title+" 已生成但写入飞书知识库失败："+err.Error(), "")
		return
	}

	card, ok := notify.Get(notify.KindFeishu)
	if !ok {
		return
	}
	m := notify.Message{Items: []notify.Item{{
		Kind: "report", KindLabel: "报告",
		RefID: meta.ID, Project: p.Name,
		Name:      title,
		Summary:   "报告已写入飞书知识库，点开查看全文。",
		DetailURL: link,
	}}}
	if _, err := card.Send(ctx, ch.Config, m); err != nil {
		log.Printf("project %s: 自动报告 %s 的推送卡片发送失败：%v", p.ID, meta.ID, err)
		h.notifier.Emit(notify.EventAttentionRequired, meta.ID, p.ID,
			"报告推送失败", title+" 已写入知识库但通知卡片发送失败："+err.Error(), "")
	}
}

// reportTitle 取报告标题：单漏洞报告用 findings.json 里模型写的 title（那是
// 这条漏洞最准确的一句话），整项目报告用项目名；取不到退回稳定的编号标题。
func reportTitle(dir string, p *project.Project, factID string) string {
	if factID != "" {
		raw, err := os.ReadFile(filepath.Join(dir, report.Findings))
		if err == nil {
			var rows []struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(raw, &rows) == nil && len(rows) > 0 && rows[0].Title != "" {
				return "漏洞报告 · " + rows[0].Title
			}
		}
		return fmt.Sprintf("漏洞报告 · %s", factID)
	}
	return "项目报告 · " + p.Name
}
