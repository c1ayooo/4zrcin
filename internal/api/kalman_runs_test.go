package api

// 卡尔曼支线工单 01 的接口面：/api/runs 把结算记录与结束类别带上线。运行行 JSON
// 由 model.Run 直接序列化（记录本身就在运行行上）；结束类别是读时推出的，包一层
// 带出，不改写运行行已有的任何字段。旧运行行（没有记录）两个字段都不出现，缺席
// 不会被读成全零。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestRunListCarriesSettleRecordAndOutcomeCategory(t *testing.T) {
	s, _ := newBindingServer(t)
	ended := time.Now()
	withRecord, err := s.Store.AddRun(model.Run{IntentID: "in_settled"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(withRecord.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.EndedAt = &ended
		r.ExitReason = "harness 报告这一轮失败"
		r.Settle = &model.SettleRecord{Facts: 1, Notes: 1, VerifiedEvidence: 1}
	}); err != nil {
		t.Fatal(err)
	}
	legacy, err := s.Store.AddRun(model.Run{IntentID: "in_legacy"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(legacy.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runs: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	rows := map[string]map[string]json.RawMessage{}
	for _, raw := range view.Runs {
		var row map[string]json.RawMessage
		if err := json.Unmarshal(raw, &row); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := json.Unmarshal(row["id"], &id); err != nil {
			t.Fatal(err)
		}
		rows[id] = row
	}

	if row := rows[withRecord.ID]; row == nil {
		t.Fatalf("运行列表缺 %s", withRecord.ID)
	} else {
		var settle model.SettleRecord
		if err := json.Unmarshal(row["settle"], &settle); err != nil {
			t.Fatalf("settle 不在 JSON 上或形状变了：%v", err)
		}
		if settle.Facts != 1 || settle.Notes != 1 || settle.VerifiedEvidence != 1 {
			t.Fatalf("结算记录 = %+v", settle)
		}
		var cat string
		if err := json.Unmarshal(row["outcome_category"], &cat); err != nil {
			t.Fatalf("outcome_category 不在 JSON 上：%v", err)
		}
		if cat != "failed_with_output" {
			t.Fatalf("结束类别 = %q，want failed_with_output", cat)
		}
	}
	if row := rows[legacy.ID]; row == nil {
		t.Fatalf("运行列表缺 %s", legacy.ID)
	} else {
		if _, ok := row["settle"]; ok {
			t.Fatalf("旧运行行 JSON 出现 settle：%s", row["settle"])
		}
		if _, ok := row["outcome_category"]; ok {
			t.Fatalf("旧运行行 JSON 出现 outcome_category：%s", row["outcome_category"])
		}
	}
}

// 审查要点 7：运行完成溯源的冻结清单（settle.fact_claims）随该运行落账的事实
// 线性增长，列表里每一行都带着它，账本大了以后 /api/runs 的负载跟着涨。列表
// 界面读不到这份清单（控制台的完成溯源走意图上的读时投影），列表响应把键省
// 掉；账本里的记录保持完整——结算记录写一次永不重写，溯源投影仍从它读。
func TestRunListOmitsSettledFactClaims(t *testing.T) {
	s, _ := newBindingServer(t)
	ended := time.Now()
	run, err := s.Store.AddRun(model.Run{IntentID: "in_provenance"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.EndedAt = &ended
		r.Settle = &model.SettleRecord{
			Facts: 2,
			Gain:  model.SettleGain{Facts: 2},
			FactClaims: []model.SettledFactClaim{
				{FactID: "f_1", ClaimVersion: 1},
				{FactID: "f_2", ClaimVersion: 3},
			},
		}
	}); err != nil {
		t.Fatal(err)
	}

	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/runs: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Runs []struct {
			ID     string          `json:"id"`
			Settle json.RawMessage `json:"settle"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	var settleRaw json.RawMessage
	for _, row := range view.Runs {
		if row.ID == run.ID {
			settleRaw = row.Settle
		}
	}
	if settleRaw == nil {
		t.Fatalf("运行列表缺 %s 或其结算记录", run.ID)
	}
	if bytes.Contains(settleRaw, []byte(`"fact_claims"`)) {
		t.Fatalf("列表行的结算记录不得携带溯源清单：%s", settleRaw)
	}
	// 其余结算字段照旧在列表行上：计数不受清单省略的影响。
	var listed model.SettleRecord
	if err := json.Unmarshal(settleRaw, &listed); err != nil {
		t.Fatalf("结算记录形状变了：%v", err)
	}
	if listed.Facts != 2 {
		t.Fatalf("列表行结算记录 = %+v", listed)
	}
	// 账本真值不动：单条读取（store）仍拿到完整清单。
	full, ok := s.Store.GetRun(run.ID)
	if !ok || full.Settle == nil || len(full.Settle.FactClaims) != 2 {
		t.Fatalf("账本里的结算记录清单被改写：%+v", full.Settle)
	}
}
