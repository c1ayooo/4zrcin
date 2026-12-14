package vulnlib

// 4z fork-owned. The operator's CVSS grading of a library entry. The Entry
// carries the three vector fields (a registered hook in vulnlib.go); this file
// is the only writer.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/c1ayooo/4zreport/cvss"
)

// ErrNotFound marks a library id no entry carries. Callers answer 404 with it.
var ErrNotFound = errors.New("漏洞条目不存在")

// SetVector saves or clears the operator-maintained CVSS vector on one entry,
// returning the saved entry. A non-empty vector must evaluate (cvss.Evaluate):
// an invalid one is refused without touching the row — storing a vector the
// library cannot score would read as a graded entry that is not. An empty
// (or blank) vector is an explicit clear. Unknown ids fail with ErrNotFound
// so callers can answer 404 instead of silently growing a row.
func (l *Library) SetVector(id, vector string) (Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := ""
	for _, k := range l.order {
		if l.byKey[k].ID == id {
			key = k
			break
		}
	}
	if key == "" {
		return Entry{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	e := *l.byKey[key]
	vector = strings.TrimSpace(vector)
	if vector == "" {
		e.CVSSVector, e.CVSSScore, e.CVSSRating = "", 0, ""
	} else {
		score, err := cvss.Evaluate(vector)
		if err != nil {
			// 一眼能行动的文案（visual-smoke S2）：点明本库只收 4.0，库的
			// 原文照带在后面；对任何非法向量同一句话，不按向量形态特判。
			return Entry{}, fmt.Errorf("评分向量用 CVSS 4.0：%w", err)
		}
		e.CVSSVector, e.CVSSScore, e.CVSSRating = score.Vector(), score.Value(), score.Rating().String()
	}
	e.UpdatedAt = time.Now()
	*l.byKey[key] = e
	return e, l.flush()
}
