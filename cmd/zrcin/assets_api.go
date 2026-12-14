package main

import (
	"log"
	"time"

	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// attachAssetLibrary opens the project's own asset library at
// <项目目录>/assets/assets.db (docs/assets.md) and arms the boot backfill:
// a fresh library (or one whose done marker is missing or from an older
// coverage version — a crashed pass included) re-mirrors the assets this
// ledger describes in the background, reading the ledger and writing only the
// library. A failure degrades to nil — this project's asset endpoints answer
// 503, the facts stay untouched — never a fatal attach. Deleting the project
// removes the directory and the library with it; no separate cleanup.
//
// The second result closes when the backfill goroutine returns (nil when no
// backfill was armed). Teardown — delete, process stop, test cleanup — waits
// on it before closing the library or removing the directory: the boot pass
// writes assets.db, so removing the tree under it either resurrects the
// directory (TempDir cleanup: "directory not empty") or reports a write into a
// closed store.
func attachAssetLibrary(p *project.Project) (*assetsmirror.Service, <-chan struct{}) {
	svc, fresh, err := assetsmirror.OpenLibrary(p.Dir)
	if err != nil {
		log.Printf("assets: 项目 %s 资产库打开失败：%v（该项目的资产接口不可用，账本不受影响）", p.ID, err)
		return nil, nil
	}
	if fresh || assetsmirror.NeedsBackfill(svc) {
		done := make(chan struct{})
		go func() {
			defer close(done)
			facts := svc.Backfill(p.ID, p.Store)
			if fresh {
				log.Printf("assets: 项目 %s 初始回填完成：%d 条事实镜像进库", p.ID, facts)
			}
		}()
		return svc, done
	}
	return svc, nil
}

// waitAssetBackfill waits until the project's boot backfill returns, bounded.
// A kit without an armed pass (or no kit) is immediately done. Callers wait
// before closing the asset library or removing the project directory: the pass
// writes assets.db, so tearing the tree down under it fails the cleanup or the
// write itself.
func waitAssetBackfill(k *kit, d time.Duration) bool {
	if k == nil || k.assetBackfillDone == nil {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-k.assetBackfillDone:
		return true
	case <-timer.C:
		return false
	}
}
