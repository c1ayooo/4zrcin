package store

// Review eligibility used by the independent review entry points.

import (
	"github.com/c1ayooo/4zrcin/internal/model"
)

// ReviewEligible reports whether a fact can be queued for an independent
// review: a report-bound finding (vuln or cred) that has not been withdrawn.
// verifier.CanReview adds the in-flight check, which is run state the store
// does not own.
func ReviewEligible(f model.Fact) bool {
	if f.Withdrawn() {
		return false
	}
	switch f.Kind {
	case "vuln", "cred":
		return true
	}
	return false
}
