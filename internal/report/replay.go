// 4z product file: replay material, the operator-facing half of a report's
// evidence copies. A report's evidence directory holds preserved originals
// named <evidence id>-<original name>; some of them are full HTTP request
// packets. ReplayRequests is the one classifier for "replayable": the
// generator calls it to stamp has_replay on report.json, and the download
// endpoint calls it before assembling the archive — one口径 so the flag and
// the download can never disagree. The packet rules themselves live in
// 4zreport/replay.

package report

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zreport/replay"
)

// ErrNoReplay means the evidence copies hold no full HTTP packet. The download
// endpoint answers 404 with it instead of producing an empty archive.
var ErrNoReplay = errors.New("报告证据里没有完整的 HTTP 请求")

// ReplayRequests 整理报告证据目录里的完整 HTTP 请求，作为复现包的输入。
// 可复现的口径归 replay 包：一条证据文件字节经 replay.Prepare 判为「生成」
// （非 Skipped）才算完整；报文截断、缺 Host、头不完整等由它给出原因。
//
// Scheme 依次取 ①请求行绝对 URL 自带的协议 ②证据行 From 的 url: 来源协议
// ③留空——保全时没记录协议就不猜，replay 对留空按 http:// 生成脚本。
// ID 是证据 id（文件名 `-` 前缀），manifest 与包内文件名都由它派生。
func ReplayRequests(dir string, db store.DB) ([]replay.Request, error) {
	evidenceDir := filepath.Join(dir, EvidenceDir)
	entries, err := os.ReadDir(evidenceDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	byID := make(map[string]model.Evidence, len(db.Evidence))
	for _, row := range db.Evidence {
		byID[row.ID] = row
	}
	var out []replay.Request
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		id, _, ok := splitEvidenceName(ent.Name())
		if !ok {
			continue
		}
		abs, ok := SafePath(dir, EvidenceDir+"/"+ent.Name())
		if !ok {
			continue
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		scheme := provenanceScheme(byID[id])
		if s := packetScheme(raw); s != "" {
			scheme = s
		}
		req := replay.Request{ID: id, Scheme: scheme, Packet: raw}
		if prepared := replay.Prepare([]replay.Request{req}); len(prepared) == 1 && !prepared[0].Skipped {
			out = append(out, req)
		}
	}
	return out, nil
}

// BuildReplayArchive assembles the downloadable replay.zip from the report's
// evidence copies. The package is the preserved original, unredacted: the
// operator asked for the reproducer explicitly, and redaction would break
// replaying. Nothing here sends a request.
func BuildReplayArchive(dir string, db store.DB, generatedAt time.Time) ([]byte, error) {
	requests, err := ReplayRequests(dir, db)
	if err != nil {
		return nil, err
	}
	if len(requests) == 0 {
		return nil, ErrNoReplay
	}
	return replay.Archive(replay.Prepare(requests), generatedAt)
}

// replayable reports whether the report's evidence copies hold at least one
// full HTTP request. It is the generator's stamp behind Meta.HasReplay; a
// read failure reads as "nothing to replay" so a report is never flagged for
// a download that would then refuse.
func replayable(dir string, db store.DB) bool {
	requests, err := ReplayRequests(dir, db)
	return err == nil && len(requests) > 0
}

// splitEvidenceName splits a report evidence file name into its evidence id
// and the original name (copyEvidence's `<id>-<name>` shape). A file without
// the separator is not an evidence copy.
func splitEvidenceName(name string) (id, rest string, ok bool) {
	i := strings.Index(name, "-")
	if i <= 0 {
		return "", "", false
	}
	return name[:i], name[i+1:], true
}

// provenanceScheme reads the scheme out of a declared source ("url:<u>").
// Empty for everything else: an artifact id or a plain file carries no
// protocol, and the evidence row is provenance, not an address.
func provenanceScheme(row model.Evidence) string {
	origin, ok := strings.CutPrefix(row.From, "url:")
	if !ok {
		return ""
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	switch parsed.Scheme {
	case "http", "https":
		return parsed.Scheme
	}
	return ""
}

// packetScheme reads the scheme from an absolute-form request line
// ("GET http://host/path HTTP/1.1"). Path-form request lines have no scheme;
// empty is the caller's signal to fall through to the evidence provenance.
func packetScheme(packet []byte) string {
	line := packet
	if i := strings.IndexByte(string(packet), '\n'); i >= 0 {
		line = packet[:i]
	}
	fields := strings.Fields(string(line))
	if len(fields) < 2 {
		return ""
	}
	parsed, err := url.Parse(fields[1])
	if err != nil {
		return ""
	}
	switch parsed.Scheme {
	case "http", "https":
		return parsed.Scheme
	}
	return ""
}
