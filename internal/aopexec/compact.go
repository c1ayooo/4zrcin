package aopexec

// Typed context-compaction detail.
//
// The harness emits compact_start / compact_end / compact_error as status
// events and attaches cyber.agent.CompactDetail to the end/error states. 4zrcin
// decodes the vendored generated message instead of a hand-written copy of the
// field numbers, so a harness field change is caught by the vendoring gate. The
// state string names the phase; the typed detail is what marks a completed
// compaction and carries the harness's own before/after measurements, so the
// consumer no longer has to match "compact" in prose.

import (
	"strconv"

	"google.golang.org/protobuf/proto"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	types "github.com/c1ayooo/4zrcin/internal/aop/types"
)

// compactDetailExtensionURL is the harness's typed compaction detail on status
// events. An absent extension is not an error: compact_start carries none, and
// an older harness may carry none at all.
const compactDetailExtensionURL = "type.googleapis.com/cyber.agent.CompactDetail"

// compactDetail is the subset of cyber.agent.CompactDetail the run records.
type compactDetail struct {
	Error        string
	KeptMessages uint64
	TokensAfter  uint64
	TokensBefore uint64
}

// findCompactDetail returns the detail carried by a status event. A payload that
// cannot be decoded keeps its error so the event still says why the measurement
// is missing.
func findCompactDetail(ev *pb.Event) (compactDetail, bool) {
	for _, ext := range ev.GetExtensions() {
		if ext == nil || ext.GetTypeUrl() != compactDetailExtensionURL {
			continue
		}
		detail, err := decodeCompactDetail(ext.GetValue())
		if err != nil {
			return compactDetail{Error: "压缩详情解码失败：" + err.Error()}, true
		}
		return detail, true
	}
	return compactDetail{}, false
}

// decodeCompactDetail decodes the generated cyber.agent.CompactDetail.
func decodeCompactDetail(raw []byte) (compactDetail, error) {
	var decoded types.CompactDetail
	if err := proto.Unmarshal(raw, &decoded); err != nil {
		return compactDetail{}, err
	}
	return compactDetail{
		Error:        decoded.GetError(),
		KeptMessages: decoded.GetKeptMessages(),
		TokensAfter:  decoded.GetTokensAfter(),
		TokensBefore: decoded.GetTokensBefore(),
	}, nil
}

// compactStatusText folds the typed measurement into the status line the run
// page already renders. An error keeps the harness's reason; a completed
// compaction shows the size change and how many messages were kept.
func compactStatusText(state string, detail compactDetail) string {
	if detail.Error != "" {
		return state + "：" + detail.Error
	}
	if detail.TokensBefore == 0 && detail.TokensAfter == 0 {
		return state
	}
	return state + " " + strconv.FormatUint(detail.TokensBefore, 10) + "→" +
		strconv.FormatUint(detail.TokensAfter, 10) +
		"（保留 " + strconv.FormatUint(detail.KeptMessages, 10) + " 条）"
}
