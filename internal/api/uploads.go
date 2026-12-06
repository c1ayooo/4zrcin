package api

// Console attachment uploads (docs/04).
//
// Files land in <CaseRoot>/_console/uploads — inside cases/, so the project
// export (which carries cases/**) takes them along, and outside .zrcin, whose
// skip rules would leave them behind. The budget reuses the journal media
// limits: one file ≤ MaxMediaBytes, one request ≤ MaxMediaTotalBytes. There is
// no type allowlist: what the operator attaches is recorded as-is (name, mime,
// bytes); whether content is readable is decided when the assistant round
// builds its prompt, not by a gate here.

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aopexec"
)

// uploadSubdir is where attachments live under the case root.
const uploadSubdir = "_console/uploads"

type uploadedFile struct {
	// Path is relative to the case root, forward slashes, so the value stays
	// portable across project export/import (same convention as
	// aopexec.Media.Path). The physical location is cases/<path>.
	Path  string `json:"path"`
	Name  string `json:"name"`
	MIME  string `json:"mime,omitempty"`
	Bytes int64  `json:"bytes"`
}

func (s *Server) uploadAttachments(w http.ResponseWriter, r *http.Request) {
	if s.CaseRoot == "" {
		writeErr(w, 500, "服务器未配置案例目录")
		return
	}
	if err := r.ParseMultipartForm(aopexec.MaxMediaBytes); err != nil {
		writeErr(w, 400, "无法解析 multipart 请求："+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	forms := r.MultipartForm.File["files"]
	if len(forms) == 0 {
		writeErr(w, 400, "缺少 files 文件字段")
		return
	}
	var total int64
	for _, fh := range forms {
		total += fh.Size
	}
	if total > aopexec.MaxMediaTotalBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": fmt.Sprintf("一次上传总量超过 %d MiB", aopexec.MaxMediaTotalBytes>>20)})
		return
	}
	dir := filepath.Join(s.CaseRoot, filepath.FromSlash(uploadSubdir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, 500, "创建上传目录失败："+err.Error())
		return
	}
	out := make([]uploadedFile, 0, len(forms))
	stamp := time.Now().UnixNano()
	for i, fh := range forms {
		if fh.Size > aopexec.MaxMediaBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": fmt.Sprintf("%s 超过单文件 %d MiB 上限", fh.Filename, aopexec.MaxMediaBytes>>20)})
			return
		}
		src, err := fh.Open()
		if err != nil {
			writeErr(w, 400, "打开上传文件失败："+err.Error())
			return
		}
		name := fmt.Sprintf("%d-%02d-%s", stamp, i, sanitizeUploadName(fh.Filename))
		dstPath := filepath.Join(dir, name)
		dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			src.Close()
			writeErr(w, 500, "写入上传文件失败："+err.Error())
			return
		}
		n, copyErr := io.Copy(dst, src)
		closeErr := dst.Close()
		src.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(dstPath)
			writeErr(w, 500, "写入上传文件失败")
			return
		}
		if n > aopexec.MaxMediaBytes {
			_ = os.Remove(dstPath)
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": fmt.Sprintf("%s 实际内容超过单文件 %d MiB 上限", fh.Filename, aopexec.MaxMediaBytes>>20)})
			return
		}
		out = append(out, uploadedFile{
			Path:  uploadSubdir + "/" + name,
			Name:  fh.Filename,
			MIME:  fh.Header.Get("Content-Type"),
			Bytes: n,
		})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"files": out})
}

// sanitizeUploadName keeps the filename inside the upload directory: only the
// base name survives, and every rune outside [A-Za-z0-9._-] becomes "_". The
// timestamp prefix the caller adds makes collisions impossible.
func sanitizeUploadName(name string) string {
	base := filepath.Base(name)
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if s := b.String(); s == "" || s == "." || s == ".." {
		return "file"
	}
	return b.String()
}
