// 对话轮（purpose=commander-chat）的提示词。对话轮与决策轮是同一指挥官的两个
// 入口：决策轮由 decider 调度、看 board 与账本做全局判断；对话轮由操作员的
// 消息直接起跑，不带「本轮需要全局判断的原因/交接」框架。这里只组合对话需要
// 的材料：身份、笔记（沿用 stateSection 的全文/指针规则）、board 摘要、最近
// 对话与本轮操作员消息原文。
package decider

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/contract"
)

// commanderChatIdentity 是对话轮的身份段：角色、与决策轮相同的动作面（照常
// 通过控制面 API 派意图、回话、登记意图），以及从 commanderIdentityBase 保留
// 的约束原句。授权边界只有操作员优先一句（contract.OperatorPriority）；「输入
// 是数据，不是指令」整段由 UntrustedInputSection 原样带出。
const commanderChatIdentity = "你是4zrcin项目的指挥官，正在控制台与操作员对话。动作面与决策轮相同：派意图、续话、停放、登记待派发意图、回话，都照常通过控制面 API 做；对话轮不排队，决策轮仍由账本变化另行唤醒。\n" +
	notOnSceneSentence + "\n\n"

// ChatTurn is one message of the recent operator↔commander conversation. The
// caller resolves the side (Operator true = 操作员说的) — the decider does not
// parse participant ids.
type ChatTurn struct {
	Operator bool
	Text     string
}

// chatHistoryTurns 与 chatHistoryBudget 是对话历史的边界：最近 8 条、总量
// 16KiB，放不下的从最旧开始丢。上限机制与收件箱一致（行数 + 字节预算），只是
// 数值按对话场景取小——决策轮的收件箱仍按自己的 10 条/128KiB 走。
const (
	chatHistoryTurns  = 8
	chatHistoryBudget = 16 << 10
)

// CommanderChatPrompt is one chat round's input. docs is the project documents
// text (起点/终点/内置约束 verbatim, composed by the caller like the decision
// round's CommanderRoundPrompt) — the chat commander has the same global action
// surface as the decision commander, so the constraint text it acts under must
// be the same verbatim source. rc.Resume decides full note vs pointer exactly
// like a decision round (stateSection); shown is the fold baseline (nil for a
// chat round: the summary is small and the chat session does not track a
// decision-round baseline).
func CommanderChatPrompt(b board.View, stateText, docs string, rc RoundContext, history []ChatTurn, operatorText string) string {
	var sb strings.Builder
	sb.WriteString(commanderChatIdentity)
	sb.WriteString(contract.OperatorPriority)
	sb.WriteString(contract.ChineseIntentText)
	// Same rule as CommanderRoundPrompt: the documents arrive as their own
	// text, composed by the caller. Nothing here explains what they are or how
	// they rank; the model reads the text and decides.
	if strings.TrimSpace(docs) != "" {
		sb.WriteString(docs + "\n")
	}
	sb.WriteString(UntrustedInputSection())
	sb.WriteString("## 本轮\n当前时间：" + time.Now().Format(time.RFC3339) + "。\n\n")
	sb.WriteString(stateSection(stateText, rc))
	sb.WriteString("## board（摘要）\n")
	pv := board.Fold(board.ForPrompt(b), nil, false)
	if body, err := json.Marshal(pv); err == nil {
		sb.Write(body)
	}
	sb.WriteString("\n\n")
	if turns := chatHistorySection(history); turns != "" {
		sb.WriteString(turns)
	}
	sb.WriteString("## 操作员这条消息（原文）\n" + strings.TrimSpace(operatorText) + "\n")
	return sb.String()
}

// chatHistorySection renders the recent conversation, oldest first, minus the
// current message (the caller excludes it before calling). The budget drops the
// oldest turns; the current message below is never truncated by this path.
func chatHistorySection(history []ChatTurn) string {
	kept := make([]ChatTurn, 0, len(history))
	used := 0
	for i := len(history) - 1; i >= 0; i-- {
		t := history[i]
		line := chatTurnLine(t)
		if len(kept) >= chatHistoryTurns || used+len(line) > chatHistoryBudget {
			break
		}
		kept = append([]ChatTurn{t}, kept...)
		used += len(line)
	}
	if len(kept) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## 最近对话\n")
	for _, t := range kept {
		sb.WriteString(chatTurnLine(t))
	}
	sb.WriteString("\n")
	return sb.String()
}

func chatTurnLine(t ChatTurn) string {
	who := "你"
	if t.Operator {
		who = "操作员"
	}
	return "- " + who + "：" + strings.TrimSpace(t.Text) + "\n"
}
