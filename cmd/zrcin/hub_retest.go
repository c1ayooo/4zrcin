package main

// 4z product file. Boot-time close-out of retests the previous process left in
// progress: the run row is converged by the kernel's recovery first, then the
// ledger row concludes as inconclusive so the double-start check does not lock
// the fact until the next restart.

import (
	"log"

	"github.com/c1ayooo/4zrcin/internal/api"
)

func restoreRetests(srv *api.Server, projectID string) {
	if srv == nil || srv.Verifier == nil {
		return
	}
	closed, err := srv.Verifier.RestoreRetests()
	if err != nil {
		log.Printf("project %s: 复测收口出错，已结案 %d 条：%v", projectID, closed, err)
		return
	}
	if closed > 0 {
		log.Printf("project %s: 重启收口 %d 条进行中的复测", projectID, closed)
	}
}
