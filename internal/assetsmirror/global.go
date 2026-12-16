package assetsmirror

// The instance-level identity graph (docs/assets.md「全局资产图与项目挂接」):
// one store file at <data>/assets/graph.db shared by every project, holding
// identities only — dedup pairs, parent chains, whitelist attrs, empty
// evidence. A project's membership is projected into it on attach (after the
// fact backfill) and kept current by the live fact mirror; observations stay
// in the project stores.

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	assetstore "github.com/c1ayooo/4zassets/store"
)

// GlobalPath is where the identity graph lives: <data>/assets/graph.db, an
// instance-level file next to the project libraries.
func GlobalPath(dataDir string) string {
	return filepath.Join(dataDir, "assets", "graph.db")
}

// OpenGlobal opens (creating if absent) the identity graph. A failure is the
// caller's cue to run without it: project libraries mirror as before, the
// global_asset_id field is omitted, and the next boot opens the file.
func OpenGlobal(dataDir string) (*Service, error) {
	path := GlobalPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	store, err := assetstore.Open(path)
	if err != nil {
		return nil, err
	}
	return &Service{Store: store}, nil
}

// globalLinkedMarker keys the per-project done flag in the project store's
// meta: the membership this project projected into the graph. The value is
// the linking time; an empty value counts as unset.
const globalLinkedMarker = "global_linked_v1"

// GlobalLinked reports whether this project's membership has been projected
// into the identity graph. A missing marker is the normal state for old
// projects (their boot pass runs the link) and after a graph write failure.
func GlobalLinked(svc *Service) bool {
	if svc == nil || svc.Store == nil {
		return false
	}
	v, ok, err := svc.Store.GetMeta(globalLinkedMarker)
	return err == nil && ok && v != ""
}

func markGlobalLinked(svc *Service) {
	if svc == nil || svc.Store == nil {
		return
	}
	if err := svc.Store.SetMeta(globalLinkedMarker, time.Now().UTC().Format(time.RFC3339)); err != nil {
		log.Printf("assets: 全局链接标记写入失败：%v（下次挂载会重跑幂等链接）", err)
	}
}

func unmarkGlobalLinked(svc *Service) {
	if svc == nil || svc.Store == nil {
		return
	}
	if err := svc.Store.SetMeta(globalLinkedMarker, ""); err != nil {
		log.Printf("assets: 全局链接标记清除失败：%v（下次挂载会重跑幂等链接）", err)
	}
}

// LinkGlobal projects this project's membership into the identity graph: every
// member asset becomes an identity row (whitelist attrs, parent resolved by
// its dedup pair) attached to the project. The project store's rows are the
// source of truth; the graph gains rows and membership, never observations.
// Idempotent — re-linking upserts, and the marker lands only after the whole
// pass, so a crashed pass re-runs on the next attach.
func (s *Service) LinkGlobal(projectID string) (int, error) {
	if s == nil || s.Store == nil || s.Global == nil {
		return 0, nil
	}
	members, err := s.Store.MemberAssets(projectID)
	if err != nil {
		return 0, err
	}
	byID := make(map[int64]assetstore.MemberAsset, len(members))
	for _, m := range members {
		byID[m.ID] = m
	}
	rows := make([]assetstore.IdentityRow, 0, len(members))
	for _, m := range members {
		row := assetstore.IdentityRow{
			Type:     string(m.Type),
			Key:      m.Key,
			Label:    m.Label,
			Attrs:    m.Attrs,
			Via:      m.Via,
			LastSeen: m.LastSeen,
		}
		if m.ParentID != 0 {
			parent, ok := byID[m.ParentID]
			if !ok {
				// Membership always carries whole chains, so a parentless
				// parent would mean a broken write upstream — surface it, do
				// not guess a root.
				return 0, fmt.Errorf("成员 %d 的父资产 %d 不在本项目成员里：成员写入不完整", m.ID, m.ParentID)
			}
			row.ParentType = string(parent.Type)
			row.ParentKey = parent.Key
		}
		rows = append(rows, row)
	}
	if err := s.Global.LinkIdentity(projectID, rows); err != nil {
		return 0, err
	}
	markGlobalLinked(s)
	return len(rows), nil
}
