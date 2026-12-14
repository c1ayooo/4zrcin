// 4z fork-owned. The read side of honeypot marking: the asset list carries a
// honeypot badge for assets the ledger's derived notes scored as a honeypot
// hit. The notes were written by the retired harness fork's honeypot extension,
// which no longer marks runs; existing notes keep rendering, nothing new is
// produced.
package api

import (
	"net/url"
	"strings"
)

// honeypotTag is the fact tag a honeypot note carries.
const honeypotTag = "honeypot"

// honeypotView is one target's badge on the assets page: the note's own
// summary verbatim (signature name, id and confidence), never re-derived here.
type honeypotView struct {
	Target  string `json:"target"`
	NoteID  string `json:"note_id,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// honeypotHits maps the ledger's honeypot notes into badge views keyed by
// exact target ("host:port") and by host. The join is on structured fields
// only (the note's tag and entity ref), never on title text.
func (s *Server) honeypotHits() (byTarget, byHost map[string]honeypotView) {
	byTarget = map[string]honeypotView{}
	byHost = map[string]honeypotView{}
	for _, f := range s.Store.ListFacts("", 0) {
		if f.Unusable() || f.Kind != "note" || f.EntityRef == "" {
			continue
		}
		marked := false
		for _, tag := range f.Tags {
			if tag == honeypotTag {
				marked = true
				break
			}
		}
		if !marked {
			continue
		}
		view := honeypotView{Target: f.EntityRef, NoteID: f.ID, Summary: f.Summary}
		for _, key := range honeypotKeys(f.EntityRef) {
			if key.hostPort != "" {
				byTarget[key.hostPort] = view
			}
			if key.host != "" {
				byHost[key.host] = view
			}
		}
	}
	return byTarget, byHost
}

// honeypotKey is one badge lookup key: the exact host:port for a service row
// and the bare host for a host row.
type honeypotKey struct {
	hostPort string
	host     string
}

// honeypotKeys derives the badge lookup keys from one note's structured
// target. A captured flow's target is a full URL — it parses to host and
// port (an explicit port, or the scheme's default), spelled the way
// splitService spells service facts, so the badge joins the host and port
// rows the assets page renders. A scan artifact's target is ip:port as
// written, which keeps its current keys.
func honeypotKeys(entityRef string) []honeypotKey {
	if strings.Contains(entityRef, "://") {
		u, err := url.Parse(entityRef)
		if err != nil || u.Hostname() == "" {
			return nil
		}
		host := u.Hostname()
		port := u.Port()
		if port == "" {
			switch u.Scheme {
			case "https":
				port = "443"
			case "http":
				port = "80"
			default:
				return nil
			}
		}
		return []honeypotKey{{hostPort: host + ":" + port, host: host}}
	}
	if host, _, ok := splitService(entityRef); ok {
		return []honeypotKey{{hostPort: entityRef, host: host}}
	}
	return []honeypotKey{{host: entityRef}}
}

// pickHoneypotView finds the badge for a host or a host:port row: the exact
// target first, then anything the brick scored on the same host.
func pickHoneypotView(byTarget, byHost map[string]honeypotView, host, port string) *honeypotView {
	if port != "" {
		if view, ok := byTarget[host+":"+port]; ok {
			return &view
		}
	}
	if view, ok := byHost[host]; ok {
		return &view
	}
	return nil
}
