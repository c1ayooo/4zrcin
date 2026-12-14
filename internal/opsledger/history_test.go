package opsledger

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func historyRecord(connection, id string) QueryRecord {
	return QueryRecord{
		ID: id, ConnectionID: connection, By: "operator",
		At: time.Now(), Statement: "UPDATE t SET a=1", Affected: 1,
	}
}

func TestQueryHistoryIsPerConnectionAndNewestFirst(t *testing.T) {
	cases := t.TempDir()
	first := historyRecord("oc_aaaaaaa", NewQueryID())
	first.Statement = "SELECT 1"
	first.ReadOnly = true
	first.Affected = 0
	if err := AppendQuery(cases, first); err != nil {
		t.Fatal(err)
	}
	second := historyRecord("oc_bbbbbbb", NewQueryID())
	if err := AppendQuery(cases, second); err != nil {
		t.Fatal(err)
	}
	third := historyRecord("oc_aaaaaaa", NewQueryID())
	third.RerunOf = first.ID
	if err := AppendQuery(cases, third); err != nil {
		t.Fatal(err)
	}

	got, err := Queries(cases, "oc_aaaaaaa", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != third.ID || got[1].ID != first.ID {
		t.Fatalf("查询历史顺序或过滤不对: %+v", got)
	}
	if !got[1].ReadOnly || got[0].Affected != 1 {
		t.Fatalf("记录的读写字段不对: %+v", got)
	}

	found, err := FindQuery(cases, "oc_aaaaaaa", first.ID)
	if err != nil || found.Statement != "SELECT 1" {
		t.Fatalf("按连接找记录不对: %+v %v", found, err)
	}
	if _, err := FindQuery(cases, "oc_bbbbbbb", first.ID); !errors.Is(err, ErrInvalidQueryID) {
		t.Fatalf("跨连接找到了别人的记录: %v", err)
	}
}

func TestQueryHistoryRejectsInvalidInput(t *testing.T) {
	cases := t.TempDir()
	record := historyRecord("oc_aaaaaaa", NewQueryID())
	record.Statement = " "
	if err := AppendQuery(cases, record); err == nil {
		t.Fatal("空语句被记入历史")
	}
	record = historyRecord("oc_aaaaaaa", "not-a-query-id")
	if err := AppendQuery(cases, record); !errors.Is(err, ErrInvalidQueryID) {
		t.Fatalf("非法查询 id 没有被拒: %v", err)
	}
	if _, err := Queries(cases, "not-a-connection", 10); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("非法连接 id 没有被拒: %v", err)
	}
}

func TestQueryHistoryCorruptLineFailsLoudly(t *testing.T) {
	cases := t.TempDir()
	dir := filepath.Join(cases, caseDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, queryHistoryFile), []byte("{not json}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Queries(cases, "oc_aaaaaaa", 10); err == nil {
		t.Fatal("损坏的历史行被静默跳过")
	}
}
