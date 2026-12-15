package nodesync

// Rule library sync: the control plane serves its library as one archive at
// a revision (published by internal/rules as .revision); the node fetches
// the archive into a staging directory, checks the revision, and swaps the
// directory in one rename. The engines' reload then reads the same mark
// (docs/rules.md, cyber-harness pkg/config/rules.go).

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/rules"
)

// ErrUnknownRevision is a revision the control plane's library is not at: a
// node asked for content that changed under it (the operator edited again
// before it finished fetching). The next push names the new revision.
var ErrUnknownRevision = errors.New("规则库没有这个版本")

// RulesRevision is the revision a library directory says it is at. Empty
// when the directory has no mark yet.
func RulesRevision(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, rules.RevisionFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Rules streams the library as tar.gz when revision is its current revision;
// any other revision is refused as unknown, so a node never receives content
// that is not the revision it was told to reload.
func (s *CaseSync) Rules(revision string, w http.ResponseWriter) error {
	if strings.TrimSpace(s.RulesDir) == "" {
		fail(w, http.StatusServiceUnavailable, "这个实例没有启用节点规则同步", nil)
		return errors.New("规则目录未配置")
	}
	cur, err := rules.New(s.RulesDir).Revision()
	if err != nil {
		fail(w, http.StatusInternalServerError, "规则版本没有算出来", err)
		return err
	}
	if revision != cur {
		fail(w, http.StatusNotFound, "规则库没有这个版本", nil)
		return fmt.Errorf("%w：要 %s，库在 %s", ErrUnknownRevision, revision, cur)
	}
	w.Header().Set("Content-Type", "application/gzip")
	if _, err := writeRulesBundle(s.RulesDir, w); err != nil {
		return err
	}
	return nil
}

// writeRulesBundle writes the whole library except the node's own report
// directory (.node): a deployed node's scan writes its own report there, and
// the control plane's report is not part of what it runs.
func writeRulesBundle(root string, w io.Writer) (int, error) {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == rules.NodeDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if err := ValidateRel(rel); err != nil {
			return fmt.Errorf("规则库里的路径 %q 无法下发：%w", rel, err)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg, Name: rel,
			Mode: int64(info.Mode().Perm()), Size: info.Size(), ModTime: info.ModTime(),
		}); err != nil {
			return err
		}
		if _, err := io.Copy(tw, f); err != nil {
			return err
		}
		files++
		return nil
	})
	if err != nil {
		tw.Close()
		gz.Close()
		return files, err
	}
	if err := tw.Close(); err != nil {
		gz.Close()
		return files, err
	}
	return files, gz.Close()
}

// applyRules brings a revision of the rule library to RulesDir: the archive
// is extracted next to it, its mark checked, then the directory is swapped
// in by renames. Anything wrong before the swap leaves the old library whole.
func (a *Agent) applyRules(ctx context.Context, revision string) (int, error) {
	if strings.TrimSpace(revision) == "" {
		return 0, errors.New("节点没有拿到要同步的规则版本")
	}
	if strings.TrimSpace(a.RulesDir) == "" {
		return 0, errors.New("节点没有配置规则目录")
	}
	if RulesRevision(a.RulesDir) == revision {
		return 0, nil
	}
	body, err := a.Client.FetchRules(ctx, revision)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	target := filepath.Clean(a.RulesDir)
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return 0, err
	}
	staging, err := os.MkdirTemp(parent, "."+filepath.Base(target)+".staging-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(staging)
	files, err := Extract(staging, body)
	if err != nil {
		return files, fmt.Errorf("解压规则包：%w", err)
	}
	if got := RulesRevision(staging); got != revision {
		return files, fmt.Errorf("规则包里的版本是 %q，要的是 %q", got, revision)
	}
	old := target + ".old"
	if err := os.RemoveAll(old); err != nil {
		return files, err
	}
	hadOld := false
	if _, err := os.Stat(target); err == nil {
		if err := os.Rename(target, old); err != nil {
			return files, fmt.Errorf("移开旧规则库：%w", err)
		}
		hadOld = true
	}
	if err := os.Rename(staging, target); err != nil {
		if hadOld {
			_ = os.Rename(old, target)
		}
		return files, fmt.Errorf("换上规则库：%w", err)
	}
	_ = os.RemoveAll(old)
	a.logf("rules: 规则库已到版本 %s（%d 个文件）", revision, files)
	return files, nil
}
