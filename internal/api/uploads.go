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
	"bytes"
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
		// 按类型识别图片：浏览器对拖拽的截图常报 application/octet-stream，
		// 只看声明 MIME 会把图片当成普通二进制。声明不是 image/ 时嗅探幻数，
		// 认出常见位图就改记对应的 image/*；其余内容维持现状。
		head := make([]byte, 512)
		headLen, _ := io.ReadFull(src, head)
		head = head[:headLen]
		mime := fh.Header.Get("Content-Type")
		if !strings.HasPrefix(strings.ToLower(mime), "image/") {
			if sniffed := sniffImageMIME(head); sniffed != "" {
				mime = sniffed
			}
		}
		name := fmt.Sprintf("%d-%02d-%s", stamp, i, sanitizeUploadName(fh.Filename))
		dstPath := filepath.Join(dir, name)
		dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			src.Close()
			writeErr(w, 500, "写入上传文件失败："+err.Error())
			return
		}
		if _, err := dst.Write(head); err != nil {
			src.Close()
			dst.Close()
			_ = os.Remove(dstPath)
			writeErr(w, 500, "写入上传文件失败："+err.Error())
			return
		}
		written, copyErr := io.Copy(dst, src)
		closeErr := dst.Close()
		src.Close()
		n := int64(len(head)) + written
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
			MIME:  mime,
			Bytes: n,
		})
	}
	writeJSON(w, http.StatusCreated, map[string]any{"files": out})
}

// sniffImageMIME recognizes the common raster formats by their magic bytes.
// The declared Content-Type wins whenever it already says image/; this is only
// the fallback for clients that label a screenshot octet-stream.
func sniffImageMIME(head []byte) string {
	switch {
	case len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return "image/png"
	case len(head) >= 3 && head[0] == 0xFF && head[1] == 0xD8 && head[2] == 0xFF:
		return "image/jpeg"
	case len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a"):
		return "image/gif"
	case len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		return "image/webp"
	case len(head) >= 2 && head[0] == 'B' && head[1] == 'M':
		return "image/bmp"
	}
	return ""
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
