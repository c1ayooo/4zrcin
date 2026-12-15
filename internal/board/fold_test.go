package board

// 工单 11：续轮只给变化（board 折叠）。
//
// 每条测试先写它避免的真实失败：会话没丢记忆的普通续轮把上一轮已逐字给过的行
// 原文重发一遍——实测同一会话相邻两轮 91% 的行逐字相同，board 占每轮输入的 52%，
// 而每轮多带的输入会被本会话之后每次请求重复带上。折叠折错的代价是模型把「没
// 给过」当成「已给过」，所以这里同时钉住折叠行的形状、基线的提交时机与
// PromptDigest 计数的真实性。
//
// 边界总纲：缺席不等于零；键为空的行没法跨轮对应，永远不折叠；重复键说明这一
// 列表的键不可靠，整表退回全文。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func foldItem(id, title, summary string) Item {
	return Item{ID: id, Title: title, Summary: summary, CreatedAt: time.Unix(0, 0).UTC()}
}

// 验收 1：普通续轮，未变的行折叠（只带键与标题），新增与变化的行全文，
// 离开列表的行两边都不出现。
func TestFoldCollapsesOnlyVerbatimUnchangedRows(t *testing.T) {
	base := View{Open: []Item{
		foldItem("in_1", "方向一", "摘要一"),
		foldItem("in_2", "方向二", "摘要二"),
		foldItem("in_3", "方向三", "摘要三"),
	}}
	s := &Shown{}
	Fold(base, s, false) // 首轮（非普通续轮）：全文，只记基线
	s.Commit()

	next := View{Open: []Item{
		foldItem("in_1", "方向一", "摘要一"),   // 未变：折叠
		foldItem("in_2", "方向二", "摘要二改了"), // 变了：全文
		foldItem("in_4", "方向四", "新增"),    // 新增：全文
		// in_3 离开列表：两边都不出现
	}}
	folded := Fold(next, s, true)
	if folded.Unchanged == nil {
		t.Fatal("普通续轮未带 unchanged：模型会把折叠行当成不存在，或把全文行重复读一遍")
	}
	rows := folded.Unchanged.Rows["open_intents"]
	if len(rows) != 1 {
		t.Fatalf("未变行应有且只有 in_1 被折叠，得到 %d 行：%v", len(rows), rows)
	}
	// 折叠行 = 键 + 标题，键按 encoding/json 字典序；正文（summary）不得回来。
	if string(rows[0]) != `{"id":"in_1","title":"方向一"}` {
		t.Fatalf("折叠行形状不对（不得带正文，键要按字典序）：%s", rows[0])
	}
	if len(folded.Open) != 2 {
		t.Fatalf("新增与变化的行应全文保留，正文列表剩 %d 行：%+v", len(folded.Open), folded.Open)
	}
	sawChanged, sawNew := false, false
	for _, it := range folded.Open {
		switch it.ID {
		case "in_1":
			t.Fatal("未变行 in_1 应折叠，不应再出现在列表里")
		case "in_2":
			sawChanged = true
			if it.Summary != "摘要二改了" {
				t.Fatalf("变化的行必须给全文，summary=%q", it.Summary)
			}
		case "in_4":
			sawNew = true
		}
	}
	if !sawChanged || !sawNew {
		t.Fatalf("变化的行或新增的行丢了：changed=%v new=%v", sawChanged, sawNew)
	}
	raw, err := json.Marshal(folded)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "in_3") || strings.Contains(string(raw), "摘要一") {
		t.Fatalf("离开列表的行两边都不出现（in_3），折叠行不带正文（摘要一）：%s", raw)
	}
	if !strings.Contains(folded.Unchanged.Note, "离开") {
		t.Fatalf("unchanged.note 必须把「缺席=离开列表」这条固定规则随数据带走：%s", folded.Unchanged.Note)
	}
}

// 验收 2：连续三轮以上，一直未变的行始终折叠——暂存提交后哈希向后带，
// 每轮都按「上一个正常结束的轮次」比较。
func TestFoldCarriesUnchangedRowsAcrossRounds(t *testing.T) {
	row := foldItem("in_1", "方向一", "摘要一")
	s := &Shown{}
	if folded := Fold(View{Open: []Item{row}}, s, false); folded.Unchanged != nil {
		t.Fatal("没有基线的第一轮必须给全文，不得凭空折叠")
	}
	s.Commit()
	for round := 2; round <= 3; round++ {
		folded := Fold(View{Open: []Item{row}}, s, true)
		if folded.Unchanged == nil || len(folded.Unchanged.Rows["open_intents"]) != 1 {
			t.Fatalf("第 %d 轮：一直未变的行应继续折叠（哈希向后带）", round)
		}
		if len(folded.Open) != 0 {
			t.Fatalf("第 %d 轮：未变行不应留在正文列表里", round)
		}
		s.Commit() // 每轮正常结束都提交，基线滚动向前
	}
}

// 验收 3：只有实时字段变了（pulse/heat/score 等）仍算「已给过」：还是折叠行，
// 且折叠行要带上新的实时字段值。
func TestFoldRowWithChangedLiveFieldStaysFolded(t *testing.T) {
	s := &Shown{}
	first := View{
		Running:  []Item{{ID: "in_run", Title: "在跑", Summary: "现场摘要", Pulse: &RunPulse{Run: "run_1", IdleSeconds: 3}}},
		Frontier: []FrontierItem{{ID: "in_f", Title: "前沿", Heat: &Heat{Score: 2}}},
		HotFacts: []FactHeat{{ID: "fa_1", Kind: "host", Title: "主机", Score: 1.5, Consumers: 2}},
	}
	Fold(first, s, false)
	s.Commit()

	next := View{
		Running:  []Item{{ID: "in_run", Title: "在跑", Summary: "现场摘要", Pulse: &RunPulse{Run: "run_1", IdleSeconds: 9}}},
		Frontier: []FrontierItem{{ID: "in_f", Title: "前沿", Heat: &Heat{Score: 3.5}}},
		HotFacts: []FactHeat{{ID: "fa_1", Kind: "host", Title: "主机", Score: 0.5, Unconsumed: true}},
	}
	folded := Fold(next, s, true)
	if folded.Unchanged == nil {
		t.Fatal("只变实时字段的轮次也应有折叠行")
	}
	runRows := folded.Unchanged.Rows["running_intents"]
	if len(runRows) != 1 {
		t.Fatalf("running_intents 应折叠 1 行，得到 %v", runRows)
	}
	// 折叠行带新的 pulse 值；键按字典序 id < pulse < title；正文不回来。
	if string(runRows[0]) != `{"id":"in_run","pulse":{"run":"run_1","started_at":"0001-01-01T00:00:00Z","idle_seconds":9,"events":0},"title":"在跑"}` {
		t.Fatalf("折叠行必须带本轮新的实时字段（idle_seconds=9）：%s", runRows[0])
	}
	frontRows := folded.Unchanged.Rows["frontier"]
	if len(frontRows) != 1 || !strings.Contains(string(frontRows[0]), `"score":3.5`) {
		t.Fatalf("frontier 只变 heat 时应折叠并带新 heat：%v", frontRows)
	}
	hotRows := folded.Unchanged.Rows["hot_facts"]
	if len(hotRows) != 1 || !strings.Contains(string(hotRows[0]), `"score":0.5`) || !strings.Contains(string(hotRows[0]), `"unconsumed":true`) {
		t.Fatalf("hot_facts 只变 score/unconsumed 时应折叠并带新值：%v", hotRows)
	}
}

// 没有已提交基线时（新会话、换会话、压缩、重启后的第一轮），ordinary 也给完整
// board——折叠的对照物不存在，硬折会把模型没见过的行当成已给过。本轮行仍要记进
// 暂存，正常结束提交后下一轮开始折叠。
func TestFoldWithoutCommittedBaselineGivesFullBoard(t *testing.T) {
	row := foldItem("in_1", "方向一", "摘要一")
	s := &Shown{}
	folded := Fold(View{Open: []Item{row}}, s, true)
	if folded.Unchanged != nil || len(folded.Open) != 1 {
		t.Fatal("没有已提交基线时必须给完整 board")
	}
	s.Commit()
	folded = Fold(View{Open: []Item{row}}, s, true)
	if folded.Unchanged == nil {
		t.Fatal("基线提交之后的普通续轮应开始折叠")
	}
}

// s == nil 原样返回：现有调用方（API 侧指挥官、金标准夹具、测试里的直接调用）
// 一个字节都不能变。
func TestFoldNilBaselineReturnsViewVerbatim(t *testing.T) {
	v := View{Open: []Item{foldItem("in_1", "方向一", "摘要一")}}
	before, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	out := Fold(v, nil, true)
	after, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("基线为 nil 时 Fold 必须原样返回：\n前 %s\n后 %s", before, after)
	}
	if out.Unchanged != nil {
		t.Fatal("基线为 nil 时不得出现 unchanged")
	}
}

// 重复键说明这个列表的键不可靠，按键折叠会把两行压成一行：整表本轮不折叠、
// 全部给全文，也不进暂存（下一轮不得按半个基线折叠）。
func TestFoldSkipsListWithDuplicateKeys(t *testing.T) {
	s := &Shown{}
	Fold(View{RecentFacts: []Item{foldItem("fa_1", "事实", "正文")}}, s, false)
	s.Commit()
	dup := View{
		Open:        []Item{foldItem("in_dup", "A", "摘要 x"), foldItem("in_dup", "B", "摘要 y")},
		RecentFacts: []Item{foldItem("fa_1", "事实", "正文")},
	}
	folded := Fold(dup, s, true)
	if len(folded.Open) != 2 {
		t.Fatalf("重复键的列表本轮要整表全文，得到 %d 行", len(folded.Open))
	}
	if _, ok := folded.Unchanged.Rows["open_intents"]; ok {
		t.Fatal("重复键的列表本轮不得折叠")
	}
	if len(folded.Unchanged.Rows["recent_facts"]) != 1 {
		t.Fatal("重复键只影响它自己的列表，其他列表照常折叠")
	}
	s.Commit()
	next := Fold(View{Open: []Item{foldItem("in_dup", "A", "摘要 x")}}, s, true)
	if next.Unchanged != nil && len(next.Unchanged.Rows["open_intents"]) > 0 {
		t.Fatal("重复键的轮次没进基线，下一轮不得按半个基线折叠")
	}
}

// 键为空的行没法跨轮对应：照常全文，也从不进基线（否则下一轮同一空键行会被
// 错误折叠）。
func TestFoldKeepsEmptyKeyRowsFull(t *testing.T) {
	noKey := Item{Title: "无 id 行", Summary: "正文"}
	s := &Shown{}
	Fold(View{Open: []Item{noKey, foldItem("in_1", "方向一", "摘要一")}}, s, false)
	s.Commit()
	folded := Fold(View{Open: []Item{noKey, foldItem("in_1", "方向一", "摘要一")}}, s, true)
	if len(folded.Open) != 1 || folded.Open[0].ID != "" {
		t.Fatalf("键为空的行照常全文，得到 %+v", folded.Open)
	}
	if len(folded.Unchanged.Rows["open_intents"]) != 1 {
		t.Fatal("有键的行不受影响，照常折叠")
	}
}

// 基线生命周期：失败轮丢弃暂存（下一轮仍按上一个正常结束的 board 比较）；
// 暂存为空时 Commit 不动已提交基线；Reset 清空两边，之后没有基线不得折叠，
// 换会话/压缩后的第一轮全文并提交，再下一轮恢复折叠。它避免的失败：Reset 之后
// 的第一次 Commit 被当成空操作吞掉，每个会话周期白白多一轮完整 board。
func TestShownCommitRollbackAndReset(t *testing.T) {
	row := foldItem("in_1", "方向一", "摘要一")
	s := &Shown{}
	Fold(View{Open: []Item{row}}, s, false)
	s.Rollback() // 这一轮没把输入交到模型手里
	if folded := Fold(View{Open: []Item{row}}, s, true); folded.Unchanged != nil {
		t.Fatal("失败轮的暂存被丢弃后，下一轮仍按上一个正常结束的 board 比较，不得出现折叠")
	}
	Fold(View{Open: []Item{row}}, s, false)
	s.Commit()
	if folded := Fold(View{Open: []Item{row}}, s, true); folded.Unchanged == nil {
		t.Fatal("正常结束的轮次提交暂存后，下一轮应折叠")
	}
	s.Commit() // 空暂存：不得把已提交基线清掉
	if folded := Fold(View{Open: []Item{row}}, s, true); folded.Unchanged == nil {
		t.Fatal("Commit 在暂存为空时必须保持已提交基线不变")
	}
	s.Reset()  // 计划内换会话 / harness 压缩
	s.Commit() // 压缩分支里 Reset 晚于同一轮的 Commit：暂存已空，不得复活旧基线
	if folded := Fold(View{Open: []Item{row}}, s, true); folded.Unchanged != nil {
		t.Fatal("Reset 之后没有基线，不得折叠：换会话/压缩后的轮次给完整 board")
	}
	Fold(View{Open: []Item{row}}, s, false) // 新会话的第一轮：全文进暂存
	s.Commit()                              // 这一轮正常结束，必须提交
	if folded := Fold(View{Open: []Item{row}}, s, true); folded.Unchanged == nil {
		t.Fatal("换会话/压缩之后第一轮全文并提交，下一轮应恢复折叠")
	}
}

// 时钟派生的字段（前提标注里的 age_seconds）不参与「相同」的比较，也不进折叠行。
// 它避免的失败：age_seconds 每轮都变，带前提标注的待派发行永远判为「有变化」、
// 永远给全文——恰恰是卡尔曼支线最想省下来的那部分。
func TestFoldIgnoresClockDerivedFieldsAtAnyDepth(t *testing.T) {
	first := FrontierItem{ID: "in_p", Title: "带前提", Premise: []kalman.PremiseNote{{Fact: "f_1", Observations: 2, Consistent: true, AgeSeconds: 60}}}
	older := first
	older.Premise = []kalman.PremiseNote{{Fact: "f_1", Observations: 2, Consistent: true, AgeSeconds: 3600}}
	s := &Shown{}
	Fold(View{Frontier: []FrontierItem{first}}, s, false)
	s.Commit()
	folded := Fold(View{Frontier: []FrontierItem{older}}, s, true)
	if len(folded.Frontier) != 0 || len(folded.Unchanged.Rows["frontier"]) != 1 {
		t.Fatalf("只有前提年龄变了，行应照常折叠：前沿 %d 行、折叠 %d 行", len(folded.Frontier), len(folded.Unchanged.Rows["frontier"]))
	}
	if row := string(folded.Unchanged.Rows["frontier"][0]); strings.Contains(row, "age_seconds") || !strings.Contains(row, `"id":"in_p"`) {
		t.Fatalf("折叠行只带键与标题，不带时钟派生字段：%s", row)
	}
	// 前提的实质内容变了（观察次数、是否一致、更正次数）才是变化，给全文。
	changed := first
	changed.Premise = []kalman.PremiseNote{{Fact: "f_1", Observations: 3, Consistent: false, AgeSeconds: 3600}}
	if folded := Fold(View{Frontier: []FrontierItem{changed}}, s, true); len(folded.Frontier) != 1 {
		t.Fatal("前提的实质内容变了，行必须给全文")
	}
}

// PromptDigest 的 shown 必须把折叠行数进去：折叠让列表切片变短，若有人按折叠后
// 的列表重算或沿用摘要，shown 变小就会把「20 行里的 3 行」当成全量。
func TestFoldDigestShownCountsFoldedRows(t *testing.T) {
	v := View{
		Facts:       FactStats{Total: 7},
		RecentFacts: []Item{foldItem("fa_1", "事实一", "正文一"), foldItem("fa_2", "事实二", "正文二")},
	}
	pv := ForPrompt(v)
	if pv.PromptDigest == nil {
		t.Fatal("夹具坏了：ForPrompt 应带 PromptDigest")
	}
	s := &Shown{}
	Fold(pv, s, false)
	s.Commit()
	folded := Fold(pv, s, true)
	if len(folded.RecentFacts) >= 2 || len(folded.Unchanged.Rows["recent_facts"]) != 2 {
		t.Fatal("夹具坏了：折叠没有生效，此断言守不住任何东西")
	}
	if folded.PromptDigest == nil {
		t.Fatal("Fold 不得动 PromptDigest：摘要与折叠是两个条件，丢不丢由调用方定")
	}
	for _, b := range folded.PromptDigest.Bounded {
		if b.List == "recent_facts" && b.Shown != 2 {
			t.Fatalf("折叠后 shown=%d，必须仍等于完整行数 2（折叠行也算已展示）", b.Shown)
		}
	}
}

// 折叠只发生在提示词副本上：不得改传入的视图（控制台与执行者投影共用它），
// 不折叠的列表原样保留，接口投影里不得出现 unchanged。
func TestFoldLeavesInputViewAndOtherListsUntouched(t *testing.T) {
	coord := &Coordination{}
	v := View{
		Open:               []Item{foldItem("in_1", "方向一", "摘要一")},
		Done:               []string{"已完成一"},
		CoverageBlindSpots: []CoverageBlindSpot{{Host: "10.0.0.5"}},
		Coordination:       coord,
		RunAttention:       []RunAttention{{Run: "run_1"}},
	}
	before, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s := &Shown{}
	Fold(v, s, false)
	s.Commit()
	folded := Fold(v, s, true)
	after, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("Fold 改了传入的视图（接口投影会跟着变）：\n前 %s\n后 %s", before, after)
	}
	if len(folded.Done) != 1 || len(folded.CoverageBlindSpots) != 1 || folded.Coordination != coord || len(folded.RunAttention) != 1 {
		t.Fatal("不在折叠表里的列表必须原样保留")
	}
	if strings.Contains(string(before), `"unchanged"`) {
		t.Fatal("接口投影（Build 的视图）不得出现 unchanged：它是提示词副本专用字段")
	}
}

// 折叠表里的每个列表都要真的折：键字段各不相同（id / key / intent_id / at）。
func TestFoldCoversEveryListInTheContract(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	s := &Shown{}
	first := View{
		Stopped:        []Item{foldItem("in_s", "停了", "摘要")},
		Waiting:        []Item{foldItem("in_w", "在等", "摘要")},
		PremiseFlips:   []kalman.Flip{{Key: "host:10.0.0.5|service", Host: "10.0.0.5"}},
		DoneProvenance: []kalman.DoneProvenance{{IntentID: "in_d", RunID: "run_1"}},
		ProgressSeries: []store.RoundCell{{At: at, Activity: 1}},
	}
	Fold(first, s, false)
	s.Commit()
	folded := Fold(first, s, true)
	rows := folded.Unchanged.Rows
	for list, key := range map[string]string{
		"stopped_intents": `"id":"in_s"`,
		"waiting_intents": `"id":"in_w"`,
		"premise_flips":   `"key":"host:10.0.0.5|service"`,
		"done_provenance": `"intent_id":"in_d"`,
		"progress_series": `"at":"2023-11-14T22:13:20Z"`,
	} {
		if len(rows[list]) != 1 || !strings.Contains(string(rows[list][0]), key) {
			t.Fatalf("%s 应按它自己的键折叠出一行，得到 %v", list, rows[list])
		}
	}
	if !strings.Contains(string(rows["stopped_intents"][0]), `"title":"停了"`) {
		t.Fatalf("有标题的类型折叠行要带标题：%s", rows["stopped_intents"][0])
	}
	if strings.Contains(string(rows["premise_flips"][0]), `"host"`) {
		t.Fatalf("折叠行只带键、标题与实时字段，其余正文不回来：%s", rows["premise_flips"][0])
	}
}
