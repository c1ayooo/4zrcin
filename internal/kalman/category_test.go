package kalman

// 4z: 结束类别到中文短语的唯一映射测试（审查要点 10）。任务书历史行是中文句子，
// 类别名夹英文枚举读起来是两截；渲染成短语的映射只写 CategoryLabel 一处，
// JSON（outcome_category、attempts、溯源）保持标识符不变。复现的真实失败：
// 同一句子里「结束类别 failed_with_output：事实 2 条」枚举与正文语言不一致，
// 每个渲染面各自翻译就会各翻各的。

import "testing"

func TestCategoryLabelRendersTheFiveCategories(t *testing.T) {
	want := map[string]string{
		CategoryCompletedWithOutput: "完成但有产出",
		CategoryCompletedSilent:     "完成且无产出",
		CategoryFailedWithOutput:    "失败但有产出",
		CategoryFailedSilent:        "失败且无产出",
		CategoryCanceled:            "已取消",
	}
	for cat, label := range want {
		if got := CategoryLabel(cat); got != label {
			t.Fatalf("CategoryLabel(%q) = %q, want %q", cat, got, label)
		}
	}
	// The five identifiers must all be covered: an unmapped category would
	// render as the raw identifier in a Chinese sentence again.
	if len(want) != 5 {
		t.Fatalf("the mapping test covers %d categories, want the 5 the package defines", len(want))
	}
	// Absence stays absence, and an identifier this build does not know is not
	// rewritten into something it is not.
	if got := CategoryLabel(""); got != "" {
		t.Fatalf("CategoryLabel(\"\") = %q, want empty", got)
	}
	if got := CategoryLabel("future_category"); got != "future_category" {
		t.Fatalf("unknown identifier rewritten: %q", got)
	}
}
