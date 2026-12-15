# kalman 分支恢复与合并记录（2026-12-15）

本文记录一次仓库元数据丢失后的定损、快照与重建，以及 `kalman` 分支合回 `master` 的经过与验证结果。**只写实测到的事实**；未验证的内容单列在「未做与遗留」。

- 日期：2026-12-15
- 涉及仓库：`/home/c1ay/4zrcin`（主仓，clone 自 `c1ayooo/4zrcin`）、`/home/c1ay/4zrcin-kalman`（原 `kalman` 分支 worktree）
- 触发：写《卡尔曼支线：结论》（`/home/c1ay/kalman-conclusions-2026-12-15.md`）期间，`/home/c1ay/4zrcin` 从磁盘消失，只剩一个 `.session-cwd-placeholder` 占位文件

## 1. 定损：内容在，历史不在

- `4zrcin-kalman/.git` 是指针文件，指向 `/home/c1ay/4zrcin/.git/worktrees/4zrcin-kalman`；主仓 `.git` 没了，`git status` 报 `fatal: not a git repository`。
- 工作树文件完整：1339 个 `.go`，`internal/kalman/` 8 个文件 1422 行，`bin/` 5 个二进制（zrcin 46M 等，12-15 00:50 构建），`.scratch/kalman/` 28 项（gate 日志、三轮对比、issues 17 个）。
- 磁盘上找不到任何 4zrcin 的 `.pack` / `objects`；`4zrcin-old`、`4zrcin-prev` 只剩 `data/`。
- GitHub `c1ayooo/4zrcin` 当时只有 `master`（最后 push 12-15 00:45Z）；`kalman` 的 46 个提交未 push，**历史不可恢复**。

## 2. 快照固化（不依赖 git）

- 归档：`/home/c1ay/4zrcin-kalman-snapshot-20261215.tar.gz`，222MB，sha256 `81950810f81fd6f9879067a77f165137a660503157203f902f35d910dbb00e20`。
- 排除 `data/`（3.3G，运行实例 SQLite WAL 正在写）与 `node_modules/`；含 `bin/`、`.scratch/`、`.build/`。`tar tzf` 共 2423 项，`/data/` 命中 0；`web/node_modules` 为 pnpm 软链，156K。
- 运行实例全程未碰：`zrcin 127.0.0.1:8091`（pid 905595）。

## 3. 重建仓库与分支

原 `kalman` 工作树里 `git init` 出的 `.git` 移到 `/home/c1ay/kalman-snapshot-git-backup-20261215` 留档，断指针文件在 `/home/c1ay/kalman-broken-git-pointer-20261215.bak`。

- **master**：`git clone https://github.com/c1ayooo/4zrcin.git /home/c1ay/4zrcin`，HEAD `d20c7f3`（origin/master 对齐，历史含文档记载的合并基点 `42c31c3`）。
- **快照导入**：`git fetch /home/c1ay/4zrcin-kalman kalman-snapshot:kalman-snapshot`，孤儿提交 `6906cfa`（2106 文件，458745 行）。
- **重建 kalman 分支**：`git commit-tree '6906cfa^{tree}' -p 42c31c3` 得 `23abdd2`，父提交取文档记载的合并基点而非 clone 来的 `d20c7f3`，这样合回 master 仍是正常的非快进合并。`kalman-snapshot` 孤儿分支保留作对照。
- **worktree 挂回**：不移动 `4zrcin-kalman` 目录（实例 cwd 指着它，mv 会让进程继续往旧 inode 写）。做法：主仓 `git worktree add /home/c1ay/wt-kalman-tmp kalman` → 把它的 `.git` 指针拷进 `4zrcin-kalman` → `git worktree repair /home/c1ay/4zrcin-kalman` → 删 `wt-kalman-tmp` → `.git/worktrees/wt-kalman-tmp` 改名 `4zrcin-kalman` 并把指针文件内容改回该路径。结果：`git worktree list` 两行，`4zrcin-kalman` 在 `kalman` 分支，`git status` 干净。

## 4. 合并

1. 在 `4zrcin-kalman`：`git merge master --no-edit`，无冲突，并进 `26ba4ac`、`d20c7f3` 两条文档提交，生成 `952319a`（16 文件变更，主要是 `docs/img/` 与文档）。
2. 在 `/home/c1ay/4zrcin`：`git merge kalman --no-edit`，fast-forward，`master` 到 `952319a`。合并内容：185 文件、+7729/−414（含 `internal/kalman/`、board 的 `premise_reliability`/`premise_flips`、`web/src/components/DoneProvenanceCard.tsx`、`web/src/lib/kalman.ts`、嵌入产物 `internal/web/static` 新哈希）。
3. 状态：`master` 比 `origin/master` 领先 2 个提交（`23abdd2`、`952319a`），**未 push**。

## 5. 验证（跑过的）

- `go build`/`go vet`：gate 第 1、2 步通过。
- 前端：`pnpm --dir web typecheck` 通过；`pnpm --dir web test` 1418 条全过（约 69s）。
- `node scripts/check-docs.mjs`：0 problems。
- 两次完整 gate（`-no-model-probe`）都停在第 3 步 `go test`，失败项两条，均与 kalman 合入无关：
  - `internal/verifier` `TestStartRetestSettlesInBackground`（`retest_test.go:479`，`the claim must be released when the run settles`）：本机连续 5 次必失败；在临时 worktree 对未合并的 `origin/master`@`d20c7f3` 单跑同一用例同样失败 → **master 既有问题**。位置：`internal/verifier/retest.go:257` 的 `defer v.release(factID)` 排在 `runRetest` 写结算状态之后，测试先看到结算状态再查 `Busy`，存在窗口。
  - `internal/api` `TestBackfillEndpoints`：临时目录 `RemoveAll cleanup: directory not empty`，单跑通过，属已知偶发。
  - `TestForkDriftOfThisRepository`：干净 clone 缺 `internal/kb/assets/entries/kbNNN.json`（被 `.gitignore` 排除），`make kb-fetch` 命中 GitHub 限速（1341 秒后重试）；从 `4zrcin-kalman` 拷进 37 个 JSON 后该用例通过。

## 6. 未做与遗留

- 46 个提交的**提交历史**（逐个 diff、提交信息）不可恢复；`23abdd2` 是单提交承载全部改动。
- 未 push；合并入 `master` 由操作员执行 push。
- `TestStartRetestSettlesInBackground` 的 master 既有失败未修。
- gate 第 4 步的 `web build` 与嵌入产物新鲜度比较、第 5–9 步（docs 检查已在 gate 外单跑、vendored 漂移、harness 构建、`bin/zrcin`/`zrcin-repair` 构建、构建清单）本次未随 gate 跑到；`make kb-fetch` 因限速未重新拉取。
- 原实例未用新二进制：仍跑 12-15 00:50 那份 `bin/zrcin`（来自原 7b9265b 工作树），本次合并没有重启实例。
