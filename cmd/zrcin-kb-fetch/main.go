// zrcin-kb-fetch pulls the templates@master knowledge source into the build
// staging directory so the next `go build` bakes the entries into the binary.
// The staged JSON is ignored by git; the source of truth is the templates
// repository. It is a maintainer build step, not a runtime action: dry-run by
// default, `-commit` performs the write. Runtime hot updates go through the
// control plane's /api/kb/source, which writes the sync-owned remote layer
// instead.
//
// Usage: go run ./cmd/zrcin-kb-fetch -repo c1ayooo/templates -ref master -commit
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/kbsource"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		if err == flag.ErrHelp {
			return
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run is separate from main so the mapping, the stale-file boundary and the
// dry-run/commit gate can be tested without a real GitHub or the repo assets.
func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("zrcin-kb-fetch", flag.ContinueOnError)
	repo := fs.String("repo", "c1ayooo/templates", "GitHub 仓库 owner/repo")
	ref := fs.String("ref", "master", "分支或标签")
	token := fs.String("token", "", "私有仓令牌（可选）")
	proxy := fs.String("proxy", "", "同步代理（可选）")
	apiBase := fs.String("api-base", "", "GitHub API 根地址（仅测试）")
	out := fs.String("out", filepath.Join("internal", "kb", "assets", "entries"), "写入的知识条目目录")
	commit := fs.Bool("commit", false, "执行写入；默认只预览")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*repo) == "" || strings.TrimSpace(*ref) == "" {
		return fmt.Errorf("-repo 与 -ref 不能为空")
	}
	archive, sha, err := kbsource.Fetch(context.Background(), *apiBase,
		strings.TrimSpace(*repo), strings.TrimSpace(*ref), strings.TrimSpace(*token), strings.TrimSpace(*proxy))
	if err != nil {
		return err
	}
	entries, err := kbsource.CanonicalMap(archive)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("仓库 %s@%s 没有可映射的知识条目（需要 entries/<id>.json）", *repo, *ref)
	}

	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)

	// Compute what the write would change before touching anything, so a
	// preview and a commit report the same plan and a read error aborts both.
	stale, err := staleJSON(*out, names)
	if err != nil {
		return err
	}
	verb := "预览"
	if *commit {
		verb = "写入"
	}
	fmt.Fprintf(stdout, "%s %s@%s (%s)：%d 条知识，%d 个过期文件\n",
		verb, *repo, *ref, shortSHA(sha), len(names), len(stale))
	if !*commit {
		return nil
	}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	for _, name := range stale {
		if err := os.Remove(filepath.Join(*out, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range names {
		if err := writeAtomic(filepath.Join(*out, name), entries[name]); err != nil {
			return err
		}
	}
	return nil
}

// staleJSON lists .json files in dir that are not in keep. Non-JSON files
// (README.md, etc.) are left alone: the directory keeps its documentation.
func staleJSON(dir string, keep []string) ([]string, error) {
	wanted := map[string]bool{}
	for _, name := range keep {
		wanted[name] = true
	}
	items, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, item := range items {
		if item.IsDir() || !strings.EqualFold(filepath.Ext(item.Name()), ".json") {
			continue
		}
		if !wanted[item.Name()] {
			out = append(out, item.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

func writeAtomic(path string, data []byte) error {
	if cur, err := os.ReadFile(path); err == nil && string(cur) == string(data) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".kb-fetch-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
