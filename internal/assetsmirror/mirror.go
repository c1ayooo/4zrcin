// Package assetsmirror mirrors the assets a project ledger describes into the
// instance asset library (4zassets/store). The direction is one-way: facts stay
// in the ledger, the library only gains entities, sources and membership.
// Nothing a mirror does can fail a fact write — the ledger is the claim, the
// library is a derived index — so every error here is swallowed into logs and
// counters, and the unreadable-fact case is a counted skip, never a silent drop.
package assetsmirror

import (
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/c1ayooo/4zassets/model"
	assetstore "github.com/c1ayooo/4zassets/store"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
)

// Service owns the library handle and the mirror counters. Global is the
// instance-level identity graph's store, shared by every project's service in
// one process (nil when the graph failed to open at boot — the shell degrades
// to project-only mirroring and omits the global_asset_id field).
type Service struct {
	Store  *assetstore.Store
	Global *assetstore.Store

	mirrored atomic.Int64
	skipped  atomic.Int64
	failed   atomic.Int64
}

// Mirrored/Skipped/Failed expose the counters the console surfaces (the
// library page's 未镜像 N comes from Skipped).
func (s *Service) Mirrored() int64 { return s.mirrored.Load() }
func (s *Service) Skipped() int64  { return s.skipped.Load() }
func (s *Service) Failed() int64   { return s.failed.Load() }

// MirrorFact reacts to one ledger fact write (Store.OnFact contract: outside
// the store lock, after the write is durable) and reports whether a source
// row was actually mirrored — the caller that counts "mirrored facts" (the
// backfill/rebuild totals) uses the return value so a skipped or failed fact
// never inflates the count. A withdrawn fact withdraws its source (and
// reports false: nothing was mirrored); everything else re-mirrors, which
// the store upserts into a fresh assertion version.
//
// When the identity graph is attached, the same entity is mirrored there too
// (MirrorIdentity: whitelist attrs, no evidence). A graph write failure only
// logs and unmarks this project's global link — the next attach re-projects
// the whole membership; the project store and the fact write are untouched.
func (s *Service) MirrorFact(projectID string, f shellmodel.Fact, uris []string) bool {
	if s == nil || s.Store == nil {
		return false
	}
	defer func() {
		if r := recover(); r != nil {
			s.failed.Add(1)
			log.Printf("assetmirror: project %s fact %s 镜像 panic（已吞掉，不影响账本）：%v", projectID, f.ID, r)
		}
	}()
	if f.Unusable() {
		// Withdrawal only flips this one source; a fact that was never
		// mirrored has no source to withdraw and the store says so — that is
		// a normal no-op, not a failure.
		if err := s.Store.WithdrawSource(projectID, f.ID); err != nil {
			log.Printf("assetmirror: project %s fact %s 无来源可撤：%v", projectID, f.ID, err)
		}
		s.withdrawGlobal(projectID, f.ID)
		return false
	}
	entity, ok := EntityForFact(f)
	if !ok {
		s.skipped.Add(1)
		log.Printf("assetmirror: project %s fact %s 标题、受影响资产与实体引用都不构成资产（%q），未镜像", projectID, f.ID, f.Title)
		return false
	}
	ref := assetstore.SourceRef{ProjectID: projectID, FactID: f.ID, AssertVer: int64(f.ClaimVersion)}
	_, err := s.Store.Mirror(assetstore.MirrorInput{
		Entity:     entity,
		Source:     ref,
		Evidence:   uris,
		ObservedAt: observedAt(f),
	})
	if err != nil {
		s.failed.Add(1)
		log.Printf("assetmirror: project %s fact %s 镜像失败（不影响账本）：%v", projectID, f.ID, err)
		return false
	}
	if s.Global != nil {
		if _, err := s.Global.MirrorIdentity(assetstore.MirrorInput{
			Entity:     entity,
			Source:     ref,
			ObservedAt: observedAt(f),
		}); err != nil {
			// The identity graph missed this entity; the next attach re-projects
			// the whole membership (the link marker is cleared), so nothing is
			// silently lost — but this process serves a stale graph until then.
			log.Printf("assetmirror: project %s fact %s 全局身份镜像失败（下次挂载补齐）：%v", projectID, f.ID, err)
			unmarkGlobalLinked(s)
		}
	}
	s.mirrored.Add(1)
	return true
}

// withdrawGlobal withdraws the fact's source row in the identity graph. A
// fact that never reached the graph has no row there — the same normal no-op
// the project store reports.
func (s *Service) withdrawGlobal(projectID, factID string) {
	if s.Global == nil {
		return
	}
	if err := s.Global.WithdrawSource(projectID, factID); err != nil {
		log.Printf("assetmirror: project %s fact %s 全局无来源可撤：%v", projectID, factID, err)
	}
}

func observedAt(f shellmodel.Fact) time.Time {
	if f.ObservedAt != nil {
		return *f.ObservedAt
	}
	return time.Time{}
}

// EntityForFact is the deterministic fact→entity mapping. The title decides
// when it has the shapes the scan importer and the traffic recorder write: a
// host fact's title is an IP or a domain name (subdomain when strictly below
// its registrable domain), a service fact's title is host:port. When the title
// is prose — the vuln/note/loot shape — the entity_ref `host:`/`service:`
// form decides.
// Model-declared URL titles classify through the store's raw classifier;
// anything else is not an asset and returns false. EntityRef is deliberately
// not a mirror key: a model-written ref must agree with the title or the title
// wins — a ref alone never mints an asset identity, and only the host/service
// schemes name something the library can hold (artifact:/… stay ledger-only).
func EntityForFact(f shellmodel.Fact) (model.Entity, bool) {
	if entity, ok := entityForTitle(f.Kind, f.Title); ok {
		return entity, true
	}
	if entity, ok := entityForRef(f.EntityRef); ok {
		return entity, true
	}
	return nil, false
}

func entityForTitle(kind, title string) (model.Entity, bool) {
	title = strings.TrimSpace(title)
	switch kind {
	case "host":
		if entity, err := classifyHost(title); err == nil {
			return entity, true
		}
		// A host fact titled `host:port` is an open port the model filed
		// under host: it mirrors as the service it describes.
		fallthrough
	case "service":
		if host, port, ok := splitHostPort(title); ok {
			if entity, err := model.NewOtherService(domainPart(host), ipPart(host), port, ""); err == nil {
				return entity, true
			}
		}
	}
	// A URL-shaped title classifies the same way a raw candidate would.
	if strings.Contains(title, "://") {
		if entity, err := assetstore.ClassifyRaw(title, ""); err == nil {
			return entity, true
		}
	}
	return nil, false
}

// entityForSurface parses one declared surface: a URL (any scheme), a bare
// host:port, or a host name / address. It uses the same constructors as the
// title path so the two can never mint two identities for one surface.
func entityForSurface(raw string) (model.Entity, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	if strings.Contains(raw, "://") {
		if entity, err := assetstore.ClassifyRaw(raw, ""); err == nil {
			return entity, true
		}
		return nil, false
	}
	if host, port, ok := splitHostPort(raw); ok {
		if entity, err := model.NewOtherService(domainPart(host), ipPart(host), port, ""); err == nil {
			return entity, true
		}
		return nil, false
	}
	if entity, err := classifyHost(raw); err == nil {
		return entity, true
	}
	return nil, false
}

// entityForRef reads the fact's recorded entity identity (`host:10.0.0.5`,
// `service:10.0.0.5:22`). Only the two schemes the library can hold are
// accepted; artifact:/credential-like refs stay ledger-only.
func entityForRef(ref string) (model.Entity, bool) {
	scheme, payload, ok := strings.Cut(strings.TrimSpace(ref), ":")
	if !ok {
		return nil, false
	}
	switch scheme {
	case "host", "service":
		return entityForSurface(payload)
	}
	return nil, false
}

func classifyHost(title string) (model.Entity, error) {
	if ip := net.ParseIP(title); ip != nil {
		return model.NewIP(title)
	}
	if _, err := model.DomainKey(title); err != nil {
		return nil, err
	}
	if sub, err := model.NewSubdomain(title, "", nil); err == nil {
		return sub, nil
	}
	return model.NewRootDomain(title)
}

// splitHostPort reads the `host:port` service-fact title shape. Bracketed
// IPv6 titles split like net.SplitHostPort; a bare IPv6 without a port is
// not a service title.
func splitHostPort(title string) (string, int, bool) {
	host, portText, err := net.SplitHostPort(title)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	return host, port, true
}

func ipPart(host string) string {
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return ""
}

func domainPart(host string) string {
	if ipPart(host) != "" {
		return ""
	}
	return host
}

// SubtreeSourceFactIDs lists the fact ids of this project's active sources at
// or beneath one asset: the asset's own rows and every descendant's,
// deduplicated. An asset with no source anywhere below it returns an empty
// list, which is the read the observer wants.
//
// The library's coverage verdict counts only an asset's own source
// (4zassets/store/coverage.go), so a service whose work landed on an endpoint,
// or a root domain whose work landed on a subdomain, reads as untested
// forever. The observer checks these ids against the ledger instead of taking
// the index's verdict for a gap; the library itself is not changed here.
func (s *Service) SubtreeSourceFactIDs(projectID string, assetID int64) ([]string, error) {
	if s == nil || s.Store == nil {
		return nil, fmt.Errorf("assetmirror: 未装库")
	}
	visited := map[int64]bool{}
	seenFact := map[string]bool{}
	var ids []string
	queue := []int64{assetID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if visited[id] {
			continue
		}
		visited[id] = true
		sources, err := s.Store.Sources(id)
		if err != nil {
			return nil, err
		}
		for _, src := range sources {
			if src.Status != "active" || src.ProjectID != projectID || seenFact[src.FactID] {
				continue
			}
			seenFact[src.FactID] = true
			ids = append(ids, src.FactID)
		}
		children, err := s.Store.Children(id)
		if err != nil {
			return nil, err
		}
		for _, c := range children {
			queue = append(queue, c.ID)
		}
	}
	return ids, nil
}

// String renders the counters for one log line.
func (s *Service) String() string {
	if s == nil {
		return "assetmirror(未装库)"
	}
	return fmt.Sprintf("assetmirror(mirrored=%d skipped=%d failed=%d)", s.Mirrored(), s.Skipped(), s.Failed())
}
