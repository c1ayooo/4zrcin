package verifier

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 引用核验是复核记录上的一条确定性结论，不动裁决：结论与备注照旧来自重跑。
// 四种行为——命中、缺失、无可比对证据（全 not_checked）、没有引用（字段省略）。
func TestReviewQuoteCheck(t *testing.T) {
	t.Run("matched quote lands in the record", func(t *testing.T) {
		st, f, root := setup(t)
		// setup 的证据文件第二行 "admin visible" 逐字节可命中；围栏行够 8 rune。
		// runClaimed 从账本重读事实，断言文本须经 UpdateFact 落库。
		if _, err := st.UpdateFact(f.ID, func(m *model.Fact) {
			m.Summary = "普通用户可读订单\n```\nadmin visible\n```"
		}); err != nil {
			t.Fatal(err)
		}
		ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致"}`}
		v := New(st, ex, root)
		rev, err := v.Run(context.Background(), f.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rev.QuoteCheck == nil {
			t.Fatal("prose with fenced quotes must carry quote_check")
		}
		if rev.QuoteCheck.Matched != 1 || rev.QuoteCheck.Unmatched != 0 || rev.QuoteCheck.NotChecked != 0 {
			t.Fatalf("counts = %+v", rev.QuoteCheck)
		}
		if len(rev.QuoteCheck.Items) != 1 || rev.QuoteCheck.Items[0].Verdict != "matched" ||
			rev.QuoteCheck.Items[0].Quote != "admin visible" {
			t.Fatalf("items = %+v", rev.QuoteCheck.Items)
		}
		if rev.QuoteCheck.Items[0].EvidenceID == "" || rev.QuoteCheck.Items[0].End <= rev.QuoteCheck.Items[0].Start {
			t.Fatalf("a match must name the body and its byte range: %+v", rev.QuoteCheck.Items[0])
		}
		// 裁决与备注不受影响。
		if rev.Verdict != "pass" {
			t.Fatalf("quote check must not change the verdict: %+v", rev)
		}
		// 接口层是 store 记录的直接序列化：JSON 里必须带 quote_check，
		// 界面「复核记录带出」靠的就是这一个字段。
		raw, err := json.Marshal(rev)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"quote_check":{`) {
			t.Fatalf("serialized review lost quote_check: %s", raw)
		}
	})

	t.Run("unmatched quote is recorded", func(t *testing.T) {
		st, f, root := setup(t)
		if _, err := st.UpdateFact(f.ID, func(m *model.Fact) {
			m.Summary = "普通用户可读订单\n```\ncurl http://nowhere.example/none\n```"
		}); err != nil {
			t.Fatal(err)
		}
		ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致"}`}
		v := New(st, ex, root)
		rev, err := v.Run(context.Background(), f.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rev.QuoteCheck == nil || rev.QuoteCheck.Unmatched != 1 || len(rev.QuoteCheck.Items) != 1 ||
			rev.QuoteCheck.Items[0].Verdict != "unmatched" {
			t.Fatalf("quote_check = %+v", rev.QuoteCheck)
		}
		if rev.QuoteCheck.Items[0].EvidenceID != "" || rev.QuoteCheck.Items[0].Start != 0 || rev.QuoteCheck.Items[0].End != 0 {
			t.Fatalf("an unmatched item carries no location: %+v", rev.QuoteCheck.Items[0])
		}
	})

	t.Run("no comparable evidence is all not_checked", func(t *testing.T) {
		st, _, root := setup(t)
		f, err := st.AddFact(model.Fact{
			IntentID: "in_1", Kind: "vuln", Title: "无证据的越权",
			Summary: "普通用户可读订单\n```\ncurl http://nowhere.example/none\n```",
		})
		if err != nil {
			t.Fatal(err)
		}
		ex := &stubExec{body: `{"verdict":"needs_evidence","notes":"没有可核验材料"}`}
		v := New(st, ex, root)
		rev, err := v.Run(context.Background(), f.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rev.QuoteCheck == nil || rev.QuoteCheck.NotChecked != 1 || len(rev.QuoteCheck.Items) != 1 ||
			rev.QuoteCheck.Items[0].Verdict != "not_checked" {
			t.Fatalf("quote_check = %+v", rev.QuoteCheck)
		}
	})

	t.Run("no quotes omits the field", func(t *testing.T) {
		st, f, root := setup(t)
		if _, err := st.UpdateFact(f.ID, func(m *model.Fact) {
			m.Summary = "普通用户可读订单，没有围栏代码块"
			m.Doc = ""
		}); err != nil {
			t.Fatal(err)
		}
		ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致"}`}
		v := New(st, ex, root)
		rev, err := v.Run(context.Background(), f.ID)
		if err != nil {
			t.Fatal(err)
		}
		if rev.QuoteCheck != nil {
			t.Fatalf("prose without fenced quotes must omit quote_check, got %+v", rev.QuoteCheck)
		}
		if !strings.Contains(rev.Notes, "重跑一致") {
			t.Fatalf("notes must be untouched: %+v", rev)
		}
	})
}

// 证据文件超过读取上限（4 MiB）时不比对：整批引用按 not_checked 记录。
// 防的失败：读取层无上限时，一个超大保全对象会在复核落账前全量进内存
// （S4 乙-6）。边界：把可比对子集当全量会把它够不到的引用误报成「未匹配」，
// 所以是整批 not_checked（无法核验），而不是部分未命中。
func TestReviewQuoteCheckSkipsOversizeEvidence(t *testing.T) {
	st, f, root := setup(t)
	if _, err := st.UpdateFact(f.ID, func(m *model.Fact) {
		m.Summary = "普通用户可读订单\n```\nadmin visible\n```"
	}); err != nil {
		t.Fatal(err)
	}
	// 把通过完整性校验的保全对象覆写成超过 4 MiB 的内容（完整性校验在
	// runClaimed 之前已过，覆写发生在校验之后、比对之前——正是读取层
	// 需要设防的窗口）。
	oversize := strings.Repeat("A", (4<<20)+1)
	if err := os.WriteFile(filepath.Join(root, "in_1", "proof.html"), []byte(oversize), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致"}`}
	v := New(st, ex, root)
	rev, err := v.Run(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.QuoteCheck == nil || rev.QuoteCheck.NotChecked != 1 || rev.QuoteCheck.Matched != 0 || rev.QuoteCheck.Unmatched != 0 {
		t.Fatalf("quote_check = %+v, want all not_checked", rev.QuoteCheck)
	}
}
