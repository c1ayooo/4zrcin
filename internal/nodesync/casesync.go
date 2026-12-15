package nodesync

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CaseSync moves case files: the whole case down as one archive, what the
// node wrote up as one upload. It is the control plane's side of the node
// face; the node's side is Client and Agent in this package.
type CaseSync struct {
	// RulesDir is the control plane's rule library (rules.go serves it as
	// archives); empty leaves the rules route unavailable.
	RulesDir string
}

// ErrForbiddenPath is a path the node may not send: outside the case, or
// one the control plane owns.
var ErrForbiddenPath = errors.New("路径不在节点可写的范围内")

// Bundle streams the case as tar.gz: every file that moves at all, with its
// path relative to the case directory. The node overlays it; what it has
// beyond the archive is its own work and stays.
func (s *CaseSync) Bundle(caseDir string, w http.ResponseWriter) error {
	var files int
	err := writeBundle(caseDir, w, &files)
	if err != nil && files == 0 {
		// Nothing was streamed yet: the client gets the reason.
		fail(w, statusCode(err), "案例包没有生成", err)
	}
	return err
}

func statusCode(err error) int {
	switch {
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrForbiddenPath):
		return http.StatusUnprocessableEntity
	}
	return http.StatusInternalServerError
}

func writeBundle(caseDir string, w io.Writer, files *int) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(caseDir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, rerr := CaseRel(caseDir, p)
		if rerr != nil {
			// The case directory itself.
			return nil
		}
		if d.IsDir() {
			if DirectionOf(rel) == Neither {
				// A directory nothing of which moves: skip it whole.
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || DirectionOf(rel) != Down && DirectionOf(rel) != Up {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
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
		*files++
		return nil
	})
	if err != nil {
		tw.Close()
		gz.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		gz.Close()
		return err
	}
	return gz.Close()
}

// Upload stores the files a node wrote under the case, as one multipart
// body: each part is one file, its case-relative path in the X-Zrcin-Path
// header. (The part's file name is not used: the parser cuts a file name
// down to its last segment, which would both misplace a file and hide a
// path that escapes.) A path the node may not write, or a file over the
// limit, fails the upload with the path named; the files before it are
// already stored — they were the node's own writing too.
func (s *CaseSync) Upload(nodeID, caseDir string, r *http.Request) (files int, bytes int64, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return 0, 0, fmt.Errorf("上传不是 multipart：%w", err)
	}
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			return files, bytes, nil
		}
		if err != nil {
			return files, bytes, err
		}
		if part.FormName() != "file" {
			part.Close()
			return files, bytes, fmt.Errorf("上传的分段应当叫 file，得到 %q", part.FormName())
		}
		rel := strings.TrimSpace(part.Header.Get("X-Zrcin-Path"))
		if err := ValidateRel(rel); err != nil {
			part.Close()
			return files, bytes, fmt.Errorf("%w：%s（%v）", ErrForbiddenPath, rel, err)
		}
		if DirectionOf(rel) != Up {
			part.Close()
			return files, bytes, fmt.Errorf("%w：%s", ErrForbiddenPath, rel)
		}
		mode := os.FileMode(0o644)
		if m := strings.TrimSpace(part.Header.Get("X-Zrcin-Mode")); m != "" {
			v, err := strconv.ParseUint(m, 8, 32)
			if err != nil || v&^0o777 != 0 {
				part.Close()
				return files, bytes, fmt.Errorf("文件 %s 的权限 %q 无效", rel, m)
			}
			mode = os.FileMode(v)
		}
		n, err := storeFile(caseDir, rel, mode, part)
		part.Close()
		if err != nil {
			return files, bytes, err
		}
		files++
		bytes += n
		if bytes > MaxFlushBytes {
			return files, bytes, fmt.Errorf("%w：本次上传超过 %d MiB", ErrTooLarge, MaxFlushBytes>>20)
		}
	}
}

// storeFile writes one uploaded file whole: into a temporary file beside
// its target, then renamed over it. A symlink at the target is replaced,
// not followed.
func storeFile(caseDir, rel string, mode os.FileMode, src io.Reader) (int64, error) {
	target := filepath.Join(caseDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".node-upload-*")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	n, err := io.Copy(tmp, io.LimitReader(src, MaxFileBytes+1))
	if err != nil {
		tmp.Close()
		return 0, err
	}
	if n > MaxFileBytes {
		tmp.Close()
		return 0, fmt.Errorf("%w：%s 超过单个文件 %d MiB 的上限", ErrTooLarge, rel, MaxFileBytes>>20)
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Chmod(name, mode); err != nil {
		return 0, err
	}
	if err := os.Rename(name, target); err != nil {
		return 0, err
	}
	return n, nil
}
