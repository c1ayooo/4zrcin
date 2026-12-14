package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// 2026-12-14，操作员报告：会话页共享现场的「热事实 · 供料」是空的。控制面的 board
// 那时不产出 hot_facts（热度模块在内核升级时没有带过来，见 internal/board/
// heat.go），面板读什么都是空的。这里锁住接口面：操作员读 /api/board 拿得到供料
// 清单，执行者会话读不到——排过序的清单对执行者会读成任务队列。
func TestOperatorBoardCarriesHotFacts(t *testing.T) {
	s, _ := newBindingServer(t)
	f, err := s.Store.AddFact(model.Fact{Kind: "vuln", Title: "SYNTHETIC-HOT-FACT", SourceRef: "synthetic-ref"})
	if err != nil {
		t.Fatal(err)
	}

	operator := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if operator.Code != http.StatusOK {
		t.Fatalf("operator board: %d %s", operator.Code, operator.Body.String())
	}
	var view struct {
		HotFacts []board.FactHeat `json:"hot_facts"`
	}
	if err := json.Unmarshal(operator.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	var row *board.FactHeat
	for i := range view.HotFacts {
		if view.HotFacts[i].ID == f.ID {
			row = &view.HotFacts[i]
		}
	}
	if row == nil {
		t.Fatalf("operator board has no hot-fact row for %s: %s", f.ID, operator.Body.String())
	}
	// No direction cites it yet, so it is unconsumed supply, and it is a vuln.
	if !row.Unconsumed || row.Consumers != 0 || row.Kind != "vuln" || row.Title != f.Title || row.Score <= 0 {
		t.Fatalf("hot-fact row = %+v", *row)
	}

	session := serveMux(t, s, harnessRequest(http.MethodGet, "/api/board"))
	if session.Code != http.StatusOK {
		t.Fatalf("session board: %d %s", session.Code, session.Body.String())
	}
	if strings.Contains(session.Body.String(), `"hot_facts"`) {
		t.Fatalf("session board carries the supply list: %s", session.Body.String())
	}
}
