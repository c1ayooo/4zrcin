package aopexec

// Typed compaction detail: the harness attaches cyber.agent.CompactDetail to
// compact_end/compact_error status events. The AOP path must record the
// boundary and the before/after numbers from that extension, not from wording
// in Status.state. The fixture builds the vendored generated message, so a
// harness field change is caught by the vendoring gate instead of a hand-copied
// field number.

import (
	"testing"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	types "github.com/c1ayooo/4zrcin/internal/aop/types"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

func compactEvent(t *testing.T, state string, detail *types.CompactDetail) *pb.Event {
	t.Helper()
	extension, err := anypb.New(detail)
	if err != nil {
		t.Fatal(err)
	}
	return &pb.Event{
		Payload:    &pb.Event_Status{Status: &pb.Status{State: state}},
		Extensions: []*anypb.Any{extension},
	}
}

func TestCompactDetailExtensionReachesTheEvent(t *testing.T) {
	got := event(compactEvent(t, "compact_end", &types.CompactDetail{KeptMessages: 12, TokensAfter: 45000, TokensBefore: 120000}))
	if got.Kind != executor.KindStatus || got.State != "compact_end" {
		t.Fatalf("status event = %+v", got)
	}
	if got.Compact == nil || got.Compact.TokensBefore != 120000 || got.Compact.TokensAfter != 45000 ||
		got.Compact.KeptMessages != 12 || got.Compact.Error != "" {
		t.Fatalf("compact detail = %+v", got.Compact)
	}
	if got.Text != "compact_end 120000→45000（保留 12 条）" {
		t.Fatalf("status text = %q", got.Text)
	}
}

func TestCompactEndMarksTheTurnAndShowsTheBoundary(t *testing.T) {
	var res executor.Result
	res.ContextTokens, res.FinalContextTokens = 120000, 120000
	absorb(&res, event(compactEvent(t, "compact_end", &types.CompactDetail{KeptMessages: 12, TokensAfter: 45000, TokensBefore: 120000})))
	if !res.Compacted || res.CompactBefore != 120000 || res.CompactAfter != 45000 || res.CompactKept != 12 {
		t.Fatalf("compaction result = %+v", res)
	}
	if res.FinalContextTokens != 0 {
		t.Fatalf("post-compaction size not reset: %d", res.FinalContextTokens)
	}
}

// A failed compaction is not a completed one: it records the error and leaves
// the context size alone, so the next round is not told to continue from a
// compacted session.
func TestCompactErrorIsNotACompletedCompaction(t *testing.T) {
	var res executor.Result
	res.ContextTokens, res.FinalContextTokens = 120000, 120000
	absorb(&res, event(compactEvent(t, "compact_error", &types.CompactDetail{Error: "provider refused"})))
	if res.Compacted || res.CompactError != "provider refused" {
		t.Fatalf("failed compaction = %+v", res)
	}
	if res.FinalContextTokens != 120000 {
		t.Fatalf("failed compaction reset the context size: %d", res.FinalContextTokens)
	}
}

// compact_start carries no detail; an older harness carries none at all. Nil
// must stay "not reported" instead of being read as a compaction.
func TestCompactWithoutDetailIsNotInferred(t *testing.T) {
	plain := &pb.Event{Payload: &pb.Event_Status{Status: &pb.Status{State: "compact_start"}}}
	if got := event(plain); got.Compact != nil {
		t.Fatalf("start event invented a detail: %+v", got.Compact)
	}
	var res executor.Result
	absorb(&res, event(plain))
	if res.Compacted || res.CompactError != "" {
		t.Fatalf("start event marked a compaction: %+v", res)
	}
}
