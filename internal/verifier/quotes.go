package verifier

// Quote checking: a deterministic cross-check the review record carries next
// to the model's verdict. The reviewer re-proves a claim by re-running it, but
// the claim's own prose transcribes commands and outputs; those fenced lines
// are supposed to be verbatim copies of the preserved evidence.
// evidencecheck.Extract pulls the candidates and CheckQuotes locates each one
// byte-for-byte. The result is a record, not a gate: it never changes the
// verdict, the notes, or dispatch.

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zreport/evidencecheck"
)

// verifiedEvidence is one evidence file that passed integrity verification,
// paired with its ledger id — the id a quote check reports so the console can
// open the exact body a quote landed in.
type verifiedEvidence struct {
	ID   string
	Path string
}

// checkReviewQuotes extracts the fenced lines from the claim's prose
// (summary + doc) and locates each one in the evidence files that passed
// integrity verification. No quotes in the prose means no field at all —
// "nothing to check" must not read as "checked, all clear". Quotes with no
// comparable body are all not_checked and still stored: that is a real
// observation about the materials, not an error.
// checkReviewQuotes pairs each integrity-verified evidence path with its
// ledger id (the id the console opens) and runs the check.
func (v *Verifier) checkReviewQuotes(db store.DB, f model.Fact, paths []string) *model.ReviewQuoteCheck {
	byPath := make(map[string]string, len(db.Evidence))
	for _, e := range db.Evidence {
		if p, err := evidence.Path(v.CaseRoot, e); err == nil {
			byPath[p] = e.ID
		}
	}
	verified := make([]verifiedEvidence, 0, len(paths))
	for _, path := range paths {
		verified = append(verified, verifiedEvidence{ID: byPath[path], Path: path})
	}
	return checkReviewQuotes(f, verified)
}

// errFileTooLarge marks a capped read that hit its cap; callers decide
// whether that is a bad artifact or an incomparable evidence file.
var errFileTooLarge = errors.New("文件超过读取大小上限")

// readFileCapped reads at most maxBytes bytes without loading the rest:
// ReadAll over a LimitReader, so an oversized file never enters memory whole.
func readFileCapped(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%w（上限 %d 字节）", errFileTooLarge, maxBytes)
	}
	return raw, nil
}

func checkReviewQuotes(f model.Fact, evidence []verifiedEvidence) *model.ReviewQuoteCheck {
	quotes := evidencecheck.Extract(f.Summary + "\n" + f.Doc)
	if len(quotes) == 0 {
		return nil
	}
	// 单文件读取上限（report-S4 乙-6）：4zreport evidencecheck 文档把正文
	// 大小上限显式交给存储读取层（单段/累计 4 MiB），外壳就是那个读取层。
	// 超限的证据不比对——把可比对子集当全量，会把够不到它的引用误报成
	// 「未匹配」；按模块语义整批 not_checked（无法核验，不是未命中）。
	const maxQuoteEvidenceBytes = 4 << 20
	oversize := false
	bodies := make([]evidencecheck.Body, 0, len(evidence))
	for _, ev := range evidence {
		raw, err := readFileCapped(ev.Path, maxQuoteEvidenceBytes)
		if err != nil {
			if errors.Is(err, errFileTooLarge) {
				oversize = true
			}
			continue
		}
		bodies = append(bodies, evidencecheck.Body{ID: ev.ID, Text: raw})
	}
	if oversize {
		bodies = nil
	}
	results, err := evidencecheck.CheckQuotes(quotes, bodies)
	if err != nil {
		// Bodies were validated before this point and unreadable files are
		// skipped above, so a list error here would be a bug. The review's own
		// verdict must not fail because its side-check could not run.
		return nil
	}
	check := &model.ReviewQuoteCheck{}
	for i, r := range results {
		item := model.ReviewQuoteItem{Quote: quotes[i], Verdict: r.Verdict.String()}
		switch r.Verdict {
		case evidencecheck.VerdictMatched:
			check.Matched++
			item.EvidenceID = r.BodyID
			item.Start, item.End = int64(r.Start), int64(r.End)
		case evidencecheck.VerdictUnmatched:
			check.Unmatched++
		default:
			check.NotChecked++
		}
		check.Items = append(check.Items, item)
	}
	return check
}
