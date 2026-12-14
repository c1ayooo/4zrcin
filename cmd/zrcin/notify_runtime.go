package main

import (
	"log"
	"path/filepath"

	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// newInstanceNotifier builds the instance notification store and engine. A read
// failure degrades to no notifications instead of aborting the hub: notify.json
// is an optional side channel, and a nil engine must not be dereferenced by the
// delivery-log wiring.
func newInstanceNotifier(dataDir string, mgr *project.Manager, apiBase string) (*notify.Store, *notify.Engine, *deliveryLog) {
	ns, err := notify.OpenStore(filepath.Join(dataDir, "notify.json"))
	if err != nil {
		log.Printf("notify: 通知配置不可用：%v（本次启动没有 IM 推送）", err)
		return nil, nil, nil
	}
	names := func(projectID string) string {
		if mgr == nil {
			return ""
		}
		if p := mgr.Get(projectID); p != nil {
			return p.Name
		}
		return ""
	}
	notifier := notify.NewEngine(ns, names, notifyLink(apiBase))
	// 投递历史随项目落 JSONL（项目删除即消失；实例级事件落实例根），
	// 重启不再清空——历史是操作员要留的，不是引擎调度态。
	sink := newDeliveryLog(
		filepath.Join(dataDir, "notify-deliveries.jsonl"),
		func(projectID string) string {
			if mgr == nil {
				return ""
			}
			if p := mgr.Get(projectID); p != nil {
				return p.Dir
			}
			return ""
		},
		func() []string {
			var dirs []string
			if mgr == nil {
				return dirs
			}
			for _, p := range mgr.All() {
				dirs = append(dirs, p.Dir)
			}
			return dirs
		},
	)
	notifier.Sink = sink
	return ns, notifier, sink
}
