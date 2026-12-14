package main

// 4z product file. Boot-time arming of the engagement's daily run window
// (4zcontrol/runwindow, internal/api/run_window.go).

import (
	"log"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// armRunWindow loads the manifest's run window into the runtime. The settings
// route validates before storing, but a hand-edited manifest can still carry
// an invalid window: it is ignored with a log line instead of refusing the
// project, and an absent one arms nothing (the engagement may run any time).
func armRunWindow(srv *api.Server, p *project.Project) {
	schedule, err := p.RunWindowSchedule()
	if err != nil {
		log.Printf("project %s: 运行窗口配置无效，按未配置处理：%v", p.ID, err)
	}
	srv.SetRunWindow(schedule, nil)
}
