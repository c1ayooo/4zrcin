package vulnlib

// 4z fork-owned. Has reports whether a declaration is already in the library.
// The notification emitted when a vulnerability is recorded must fire on the
// first declaration only: a review (unverified → verified) upserts the same
// fact again, and that is not a new finding.

func (l *Library) Has(projectID, sourceID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.byKey[keyOf(projectID, sourceID)]
	return ok
}
