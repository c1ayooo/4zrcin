package api

// 卡尔曼支线工单 03：意图读取接口的溯源带出。内核 api.go 里只留一行调用
// （getIntent 的单条与 listIntents 的整页）；这里放包装与可见范围。
//
// 可见范围：溯源与「完成但无产出依据」的标注是指挥官与操作员的核对材料，执行者
// 的读取不带——与 board 的 ForSession 同一条界（caller(r).agent 是执行者的
// 凭据面）。溯源只在读时算，接口不改写意图行已有的任何字段。

import (
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/retrieval"
)

// intentListPage wraps the intent list page for the wire: an additive
// done_provenance map keyed by intent id. The embedded page keeps its exact
// existing JSON shape, so a page without provenance marshals unchanged.
type intentListPage struct {
	retrieval.IntentPage
	DoneProvenance map[string]kalman.DoneProvenance `json:"done_provenance,omitempty"` // 4z
}

// withDoneProvenance wraps the page for command/operator callers; a harness
// executor's read gets the page untouched.
func withDoneProvenance(s *Server, r *http.Request, page retrieval.IntentPage) any {
	if s.caller(r).agent {
		return page
	}
	out := intentListPage{IntentPage: page}
	for _, in := range page.Intents {
		p := kalman.DoneProvenanceFor(s.Store, in) // 4z: 读时溯源，不写回意图行
		if p == nil {
			continue
		}
		if out.DoneProvenance == nil {
			out.DoneProvenance = make(map[string]kalman.DoneProvenance, len(page.Intents))
		}
		out.DoneProvenance[in.ID] = *p
	}
	return out
}
