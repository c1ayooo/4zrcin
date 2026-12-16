package sidequestion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// httptestServer 起一个 OpenAI 兼容假网关，捕获请求体供断言用。
func httptestServer(t *testing.T, capture func([]byte), response string) *httptest.Server {
	t.Helper()
	return testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		capture(b)
		_, _ = w.Write([]byte(response))
	}))
}

// 复现：上下文裁剪按固定顺序吃历史——先丢 20 条之外的老问答，再从最老丢起，
// 最近问答始终保留；过程文本最后才被截断。若顺序反了（先截过程、或丢最近的
// 问答），最近上下文就没了，旁路回答会退化为只看问题本身。
func TestBuildMessagesKeepsRecentDropsOldest(t *testing.T) {
	s := Snapshot{RunID: "r1", IntentTitle: "横移", Process: strings.Repeat("过程\n", 200)}
	var history []Exchange
	for i := 0; i < 30; i++ {
		history = append(history, Exchange{
			ID: "", Status: "completed", Question: strings.Repeat("问", 80), Answer: fmt.Sprintf("%s#%d", strings.Repeat("答", 80), i),
			CreatedAt: time.Unix(int64(i), 0),
		})
	}
	// 小预算：连基础材料+问题都放不下 20 条，必须逐条丢最老的。
	msgs, info, err := BuildMessages(s, history, "现在的进展如何", 3000)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if info.RecentExchanges == 30 {
		t.Fatalf("预算 %d 应该迫使丢历史，却全保留了", 3000)
	}
	if info.DroppedOlder == 0 {
		t.Fatalf("应记录被丢弃的更早问答，got %+v", info)
	}
	if info.RecentExchanges <= 0 || info.RecentExchanges >= 20 {
		t.Fatalf("应保留部分但不是全部最近问答，got %+v", info)
	}
	if info.RecentExchanges > MaxRecentExchanges {
		t.Fatalf("最多保留 %d 条，got %d", MaxRecentExchanges, info.RecentExchanges)
	}
	// 最后一条历史必须还在，最老的必须不在（丢最老的，不丢最近的）。
	last := history[len(history)-1]
	joined := messageText(msgs)
	if !strings.Contains(joined, last.Answer) {
		t.Fatal("最近的问答被丢弃了")
	}
	if strings.Contains(joined, history[0].Answer) && info.RecentExchanges < 30 {
		t.Fatal("最老的问答应先被丢弃")
	}
}

// 复现：问题+指令本身就超预算时没有任何可裁的东西，必须报错而不是静默
// 发一个必然被网关拒绝、或被默认值掩盖的请求。
func TestBuildMessagesBudgetError(t *testing.T) {
	_, _, err := BuildMessages(Snapshot{}, nil, strings.Repeat("问", 5000), 100)
	if !errors.Is(err, ErrContextBudget) {
		t.Fatalf("err = %v, want ErrContextBudget", err)
	}
}

// 复现：历史丢光后仍超预算，开始对半截过程文本（保留尾部——最新工作在尾部），
// 且被截断要被记录，否则控制台无法说明回答依据了多少过程。
func TestBuildMessagesTrimsProcessTail(t *testing.T) {
	s := Snapshot{RunID: "r1", IntentTitle: "横移", Process: strings.Repeat("x", 8000) + "尾部标记"}
	msgs, info, err := BuildMessages(s, nil, "总结", 600)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !info.ProcessTrimmed {
		t.Fatalf("应记录过程截断，got %+v", info)
	}
	if info.EstimatedTokens > 600 {
		t.Fatalf("估计 %d 超预算 600", info.EstimatedTokens)
	}
	if !strings.Contains(messageText(msgs), "尾部标记") {
		t.Fatal("截断应保留尾部（最新工作），却把尾部丢了")
	}
}

// 复现：过程文本从事件流提炼——只取模型正文与工具调用/结果摘要，用量、
// 状态、守卫行不进来；否则旁路上下文被无关行撑爆。
func TestCaptureProcessSelectsModelTextAndTools(t *testing.T) {
	ok := true
	bad := false
	events := []executor.Event{
		{Kind: executor.KindMessage, Role: "assistant", Text: "模型的话"},
		{Kind: executor.KindMessage, Role: "user", Text: "用户的话不应出现"},
		{Kind: executor.KindToolCall, Tool: "curl", Text: "args"},
		{Kind: executor.KindToolResult, Tool: "curl", OK: &ok, Text: "输出"},
		{Kind: executor.KindToolResult, Tool: "nmap", OK: &bad},
		{Kind: executor.KindUsage, Tokens: 999},
		{Kind: executor.KindStatus, Text: "compacting"},
	}
	got := CaptureProcess(events, 0)
	for _, want := range []string{"[模型] 模型的话", "[工具] curl args", "[结果] curl（ok）输出", "[结果] nmap（失败）"} {
		if !strings.Contains(got, want) {
			t.Fatalf("缺 %q，got %q", want, got)
		}
	}
	for _, no := range []string{"用户的话", "999", "compacting"} {
		if strings.Contains(got, no) {
			t.Fatalf("不应含 %q，got %q", no, got)
		}
	}
}

// ChatPlain 走的是纯文本通道：请求体不得携带 tools，也不得开 JSON mode
// （旁路回答是散文，不是决策对象）。没有 tools 字段是「无工具执行」在
// 线上的唯一保证。
func TestChatPlainSendsNoTools(t *testing.T) {
	var body map[string]any
	srv := httptestServer(t, func(reqBody []byte) {
		json.Unmarshal(reqBody, &body)
	}, `{"choices":[{"message":{"content":"好"},"finish_reason":"stop"}],"usage":{"total_tokens":7}}`)
	c, err := modelclient.NewWithProvider(srv.URL, "k", "m", "openai")
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.ChatPlain(context.Background(), []modelclient.Message{{Role: "user", Content: "问题"}})
	if err != nil {
		t.Fatalf("ChatPlain: %v", err)
	}
	if res.Content != "好" || res.Usage.TotalTokens != 7 {
		t.Fatalf("res = %+v", res)
	}
	if _, has := body["tools"]; has {
		t.Fatal("旁路请求带了 tools 字段")
	}
	if _, has := body["response_format"]; has {
		t.Fatal("旁路请求开了 JSON mode")
	}
}
