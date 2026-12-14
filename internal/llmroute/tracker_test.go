package llmroute

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 选号纯逻辑：假时钟驱动，无 sleep。
// 链：A1 → A2 → B（A 家两个号、B 家一个号），与操作员场景一致。

func testRoute() settings.Route {
	return settings.Route{
		Connections: []settings.Connection{
			{ID: "conn-a", Label: "A 家", BaseURL: "https://a.example.com/v1", Model: "model-a"},
			{ID: "conn-b", Label: "B 家", BaseURL: "https://b.example.com/v1", Model: "model-b"},
		},
		Keys: []settings.Key{
			{ID: "a1", ConnectionID: "conn-a", Label: "A1", APIKey: "sk-a1"},
			{ID: "a2", ConnectionID: "conn-a", Label: "A2", APIKey: "sk-a2"},
			{ID: "b1", ConnectionID: "conn-b", Label: "B1", APIKey: "sk-b1"},
		},
	}
}

func newTracker() (*Tracker, *time.Time) {
	now := time.Unix(1_800_000_000, 0)
	t := NewTracker(func() time.Time { return now })
	return t, &now
}

func TestSelectFollowsChainAndPinnedFirst(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	if got, ok := tr.Select(r); !ok || got != "a1" {
		t.Fatalf("Select = %q %v, want a1", got, ok)
	}
	r.Pinned = "b1"
	if got, ok := tr.Select(r); !ok || got != "b1" {
		t.Fatalf("pinned Select = %q %v, want b1", got, ok)
	}
	// 指定的号停用后回到链序；pinned 也清不掉链。
	r.Keys[2].Disabled = true
	if got, ok := tr.Select(r); !ok || got != "a1" {
		t.Fatalf("disabled pinned Select = %q %v, want a1", got, ok)
	}
}

func TestKeyScopedCooldownSkipsOnlyThatKey(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureAuth, "API error (402): insufficient quota")
	if got, ok := tr.Select(r); !ok || got != "a2" {
		t.Fatalf("after a1 quota failure Select = %q %v, want a2", got, ok)
	}
	tr.RecordFailure(r, "a2", FailureRate, "API error (429): rate limited")
	if got, ok := tr.Select(r); !ok || got != "b1" {
		t.Fatalf("after a2 rate failure Select = %q %v, want b1", got, ok)
	}
}

func TestConnectionScopedCooldownSkipsTheWholeVendor(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureConnection, "dial tcp: connection refused")
	if got, ok := tr.Select(r); !ok || got != "b1" {
		t.Fatalf("after connection failure Select = %q %v, want b1", got, ok)
	}
}

func TestLadderStepsAndExpiry(t *testing.T) {
	tr, now := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	st := tr.Snapshot()["a1"]
	if want := now.Add(time.Minute); !st.CooldownUntil.Equal(want) {
		t.Fatalf("1st trip cooldown = %v, want %v", st.CooldownUntil, want)
	}
	tr.RecordFailure(r, "a1", FailureAuth, "401") // 冷却期内再失败（同一号仍可被记账）
	st = tr.Snapshot()["a1"]
	if want := now.Add(5 * time.Minute); !st.CooldownUntil.Equal(want) {
		t.Fatalf("2nd trip cooldown = %v, want %v", st.CooldownUntil, want)
	}
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	if st = tr.Snapshot()["a1"]; !st.CooldownUntil.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("3rd trip cooldown = %v, want +30m", st.CooldownUntil)
	}
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	if st = tr.Snapshot()["a1"]; !st.CooldownUntil.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("4th trip must repeat the last rung, got %v", st.CooldownUntil)
	}
	// 冷却结束：该号重新可选。
	*now = now.Add(31 * time.Minute)
	if got, ok := tr.Select(r); !ok || got != "a1" {
		t.Fatalf("after expiry Select = %q %v, want a1", got, ok)
	}
}

func TestSuccessClearsState(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	tr.RecordSuccess("a1")
	if tr.Open("a1") {
		t.Fatal("success did not clear the cooldown")
	}
	if got, ok := tr.Select(r); !ok || got != "a1" {
		t.Fatalf("Select = %q %v, want a1", got, ok)
	}
}

func TestResetScopes(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	tr.RecordFailure(r, "b1", FailureConnection, "refused")
	tr.Reset(r, "a1", "")
	if !tr.Open("b1") || tr.Open("a1") {
		t.Fatal("key-scoped reset cleared the wrong entries")
	}
	tr.Reset(r, "", "conn-b")
	if tr.Open("b1") {
		t.Fatal("connection-scoped reset missed b1")
	}
	tr.RecordFailure(r, "a1", FailureAuth, "401")
	tr.RecordFailure(r, "b1", FailureConnection, "refused")
	tr.Reset(r, "", "")
	if tr.Open("a1") || tr.Open("b1") {
		t.Fatal("full reset left entries behind")
	}
}

func TestExhaustedWhenEverythingCools(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	for _, id := range []string{"a1", "a2", "b1"} {
		tr.RecordFailure(r, id, FailureAuth, "401")
	}
	if got, ok := tr.Select(r); ok {
		t.Fatalf("Select = %q with everything cooling, want exhausted", got)
	}
}

func TestLastErrorRecorded(t *testing.T) {
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureQuota, "insufficient balance")
	if got := tr.Snapshot()["a1"].LastError; got != "insufficient balance" {
		t.Fatalf("LastError = %q", got)
	}
}

// The timeout class cools the whole connection (a timing-out vendor fails on
// every key of it), and FailureFromClass carries it through from the shared
// classifier's "timeout" reason code.
func TestTimeoutClassIsConnectionScoped(t *testing.T) {
	if got := FailureFromClass("timeout"); got != FailureTimeout {
		t.Fatalf("FailureFromClass(timeout) = %v, want FailureTimeout", got)
	}
	if FailureTimeout.KeyScoped() {
		t.Fatal("timeout must cool the connection, not one key")
	}
	tr, _ := newTracker()
	r := testRoute()
	tr.RecordFailure(r, "a1", FailureTimeout, "408")
	for _, id := range []string{"a1", "a2"} {
		if !tr.Open(id) {
			t.Fatalf("key %s stayed open after a connection-scoped timeout", id)
		}
	}
	if tr.Open("b1") {
		t.Fatal("unrelated connection cooled alongside the timeout")
	}
}
