package vulnlib

import (
	"strings"
	"testing"
)

func vectorLib(t *testing.T) (*Library, string) {
	t.Helper()
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f_1", Title: "越权读订单"})
	if err != nil {
		t.Fatal(err)
	}
	return l, e.ID
}

// SetVector 只收合法的 CVSS 4.0 向量：非法输入报错且不落库——存一个库算不
// 出分的向量，等于给操作员一个看起来评过分的条目。
func TestSetVectorRejectsInvalidWithoutWriting(t *testing.T) {
	l, id := vectorLib(t)
	for _, bad := range []string{
		"CVSS:4.0/AV:x",
		"CVSS:3.1/AV:N/AC:L",
		"not a vector",
		"CVSS:4.0",
	} {
		if _, err := l.SetVector(id, bad); err == nil {
			t.Fatalf("SetVector(%q) should fail", bad)
		}
	}
	list := l.List("", "", 0)
	if list[0].CVSSVector != "" || list[0].CVSSScore != 0 || list[0].CVSSRating != "" {
		t.Fatalf("failed calls must not write: %+v", list[0])
	}
}

// 合法向量存的是 Evaluate 规范化后的向量：底层库把取默认值的度量省略
// （E:X 消失，E:U 保留），分数与等级同源，界面回显的就是这一份。
func TestSetVectorStoresNormalizedVectorScoreRating(t *testing.T) {
	l, id := vectorLib(t)
	e, err := l.SetVector(id, "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N/E:X")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.CVSSVector, "E:X") {
		t.Fatalf("default-valued metric should be normalized away: %s", e.CVSSVector)
	}
	if e.CVSSVector == "" || e.CVSSScore <= 0 || e.CVSSScore >= 10 {
		t.Fatalf("score missing or out of range: %+v", e)
	}
	switch e.CVSSRating {
	case "none", "low", "medium", "high", "critical":
	default:
		t.Fatalf("rating %q is not a closed-enum name", e.CVSSRating)
	}
	// 从新开的库实例读回：落盘的与返回的一致。
	again, err := Open(l.root)
	if err != nil {
		t.Fatal(err)
	}
	round := again.List("", "", 0)[0]
	if round.CVSSVector != e.CVSSVector || round.CVSSScore != e.CVSSScore || round.CVSSRating != e.CVSSRating {
		t.Fatalf("persisted entry drifted: %+v vs %+v", round, e)
	}
}

// 空串是显式清除：三字段一起清，不留半份。
func TestSetVectorEmptyClears(t *testing.T) {
	l, id := vectorLib(t)
	if _, err := l.SetVector(id, "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"); err != nil {
		t.Fatal(err)
	}
	e, err := l.SetVector(id, "  ")
	if err != nil {
		t.Fatalf("blank vector means clear, got %v", err)
	}
	if e.CVSSVector != "" || e.CVSSScore != 0 || e.CVSSRating != "" {
		t.Fatalf("clear left residue: %+v", e)
	}
}

// 向量是操作员手工维护的字段：同一事实重声明（钩子镜像整条 Entry）不得把
// 它冲掉，跟 ID、创建时间同一条保留规则。
func TestUpsertKeepsOperatorVector(t *testing.T) {
	l, id := vectorLib(t)
	set, err := l.SetVector(id, "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "越权读订单", Summary: "改写后的摘要",
	})
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ID != set.ID {
		t.Fatal("re-declaration must keep the entry id")
	}
	if fresh.CVSSVector != set.CVSSVector || fresh.CVSSScore != set.CVSSScore || fresh.CVSSRating != set.CVSSRating {
		t.Fatalf("re-declaration wiped the operator vector: %+v", fresh)
	}
}

// 未知 id 报错：上层据此回 404，不静默造一条。
func TestSetVectorUnknownID(t *testing.T) {
	l, _ := vectorLib(t)
	if _, err := l.SetVector("gv_nope", "CVSS:4.0/AV:N/AC:L/AT:N/PR:N/UI:N/VC:H/VI:H/VA:H/SC:N/SI:N/SA:N"); err == nil {
		t.Fatal("unknown id must fail")
	}
}
