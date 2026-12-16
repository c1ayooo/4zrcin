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
// global is the instance-level identity graph (nil when it failed to open at
// boot): when present, the boot pass ends with LinkGlobal — the project's
// membership projected into the graph — either right after the backfill or,
// for an already backfilled project, whenever the link marker is missing.
//
// The second result closes when the boot pass (backfill + link) returns (nil
// when nothing was armed). Teardown — delete, process stop, test cleanup —
// waits on it before closing the library or removing the directory: the boot
// pass writes assets.db, so removing the tree under it either resurrects the
// directory (TempDir cleanup: "directory not empty") or reports a write into
// a closed store.
func attachAssetLibrary(p *project.Project, global *assetsmirror.Service) (*assetsmirror.Service, <-chan struct{}) {
	svc, fresh, err := assetsmirror.OpenLibrary(p.Dir)
	if err != nil {
		log.Printf("assets: 项目 %s 资产库打开失败：%v（该项目的资产接口不可用，账本不受影响）", p.ID, err)
		return nil, nil
	}
	if global != nil {
		svc.Global = global.Store
	}
	needBackfill := fresh || assetsmirror.NeedsBackfill(svc)
	needLink := global != nil && !assetsmirror.GlobalLinked(svc)
	if needBackfill || needLink {
		done := make(chan struct{})
		go func() {
			defer close(done)
			if needBackfill {
				facts := svc.Backfill(p.ID, p.Store)
				if fresh {
					log.Printf("assets: 项目 %s 初始回填完成：%d 条事实镜像进库", p.ID, facts)
				}
			}
			if needLink {
				if n, err := svc.LinkGlobal(p.ID); err != nil {
					log.Printf("assets: 项目 %s 全局资产图链接失败（下次挂载重跑）：%v", p.ID, err)
				} else if needBackfill {
					log.Printf("assets: 项目 %s 全局资产图链接完成：%d 个成员身份进图", p.ID, n)
				}
			}
		}()
		return svc, done
	}
	return svc, nil
}

// openGlobalAssets opens the instance-level identity graph at boot. A failure
// degrades to nil — project libraries mirror as before and the
// global_asset_id field is omitted everywhere; the next boot opens the file.
func openGlobalAssets(dataDir string) *assetsmirror.Service {
	svc, err := assetsmirror.OpenGlobal(dataDir)
	if err != nil {
		log.Printf("assets: 全局资产图打开失败：%v（各项目的资产接口照常，global_asset_id 字段省略）", err)
		return nil
	}
	return svc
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
