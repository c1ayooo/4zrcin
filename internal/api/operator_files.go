package api

// 4z: 操作员上传的文件（会话页指挥官对话的附件）。指挥官隔着控制面工作，没有读本地
// 文件的工具，所以文件除了落在项目目录，还要有一个它能调用的读取接口；消息正文带
// 的是名字、大小与这个接口路径。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/c1ayooo/4zrcin/internal/store"
)

const (
	// operatorFileMaxBytes caps one upload: these are briefs, lists and
	// outputs pasted in by hand, not evidence dumps.
	operatorFileMaxBytes = 32 << 20
	// operatorFileTextRunes is how much of a text file rides along with its
	// record, so a reader gets a small file from the metadata read alone.
	operatorFileTextRunes = 16 << 10
	operatorFileNameMax   = 255
	operatorFilesDir      = "operator-files"
)

// operatorFile is one uploaded file's record. It is written beside the file as
// JSON (<id>.json) and read back by listing the directory: nothing is lost on
// restart and there is no second index to keep in step.
type operatorFile struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Size   int64     `json:"size"`
	SHA256 string    `json:"sha256"`
	At     time.Time `json:"at"`
}

// operatorFileView is what the API answers.
type operatorFileView struct {
	operatorFile
	// Path is where the bytes are, relative to the project directory.
	Path       string `json:"path"`
	URL        string `json:"url"`
	ContentURL string `json:"content_url"`
	// Text is present only for a text file that fits the inline budget.
	Text string `json:"text,omitempty"`
}

func (s *Server) operatorFilesRoot() string {
	return filepath.Join(s.projectDir(), operatorFilesDir)
}

// operatorFileID accepts only the ids this package generates (file_ plus
// seven lowercase base32 characters), so no path ever contains a separator,
// a dot or anything a caller chose.
func operatorFileID(id string) bool {
	const code = len("file_") + 7
	if len(id) != code || !strings.HasPrefix(id, "file_") {
		return false
	}
	for _, c := range id[len("file_"):] {
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return false
		}
	}
	return true
}

func (s *Server) registerOperatorFiles(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/files", s.uploadOperatorFile)
	mux.HandleFunc("GET /api/files", s.listOperatorFiles)
	mux.HandleFunc("GET /api/files/{id}", s.getOperatorFile)
	mux.HandleFunc("GET /api/files/{id}/content", s.operatorFileContent)
	mux.HandleFunc("DELETE /api/files/{id}", s.deleteOperatorFile)
}

func operatorFileViewOf(rec operatorFile, data []byte) operatorFileView {
	view := operatorFileView{
		operatorFile: rec,
		Path:         operatorFilesDir + "/" + rec.ID,
		URL:          "/api/files/" + rec.ID,
		ContentURL:   "/api/files/" + rec.ID + "/content",
	}
	if text, ok := operatorFileText(data); ok {
		view.Text = text
	}
	return view
}

// operatorFileText returns the inline text of a file that is small, valid
// UTF-8 and free of control characters: anything else is binary material and
// is read through the content endpoint.
func operatorFileText(data []byte) (string, bool) {
	if len(data) == 0 || !utf8.Valid(data) || utf8.RuneCount(data) > operatorFileTextRunes {
		return "", false
	}
	for _, r := range string(data) {
		if r < 0x20 && r != '\t' && r != '\n' && r != '\r' {
			return "", false
		}
	}
	return string(data), true
}

// uploadOperatorFile stores the multipart part named "file".
func (s *Server) uploadOperatorFile(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, operatorFileMaxBytes+(1<<20))
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "上传失败：请求里没有 file 字段，或超过 32 MiB")
		return
	}
	defer file.Close()
	name := filepath.Base(strings.TrimSpace(header.Filename))
	if name == "" || name == "." || name == "/" || utf8.RuneCountInString(name) > operatorFileNameMax {
		writeErr(w, http.StatusBadRequest, "上传失败：文件名为空或超过 255 个字符")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, operatorFileMaxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取上传内容失败")
		return
	}
	if len(data) > operatorFileMaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "上传失败：文件超过 32 MiB")
		return
	}
	root := s.operatorFilesRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, "创建上传目录失败："+err.Error())
		return
	}
	sum := sha256.Sum256(data)
	rec := operatorFile{
		ID: store.NewID("file"), Name: name, Size: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]), At: time.Now().UTC(),
	}
	path := filepath.Join(root, rec.ID)
	if err := writeFileAtomic(path, data, 0o644); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存上传失败："+err.Error())
		return
	}
	if err := writeJSONFileAtomic(path+".json", rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存上传记录失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, operatorFileViewOf(rec, data))
}

// writeFileAtomic lands the bytes under their final name in one rename, so a
// reader never sees a half-written file.
func writeFileAtomic(target string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".upload-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}

// readOperatorFiles lists the directory, newest first. A record whose file is
// gone is reported, not skipped: the list would otherwise promise nothing is
// wrong while a message still points at the missing file.
func (s *Server) readOperatorFiles() ([]operatorFile, error) {
	entries, err := os.ReadDir(s.operatorFilesRoot())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []operatorFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.operatorFilesRoot(), entry.Name()))
		if err != nil {
			return nil, err
		}
		var rec operatorFile
		if err := json.Unmarshal(raw, &rec); err != nil || !operatorFileID(rec.ID) {
			return nil, errors.New("上传记录无法读取：" + entry.Name())
		}
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].At.Equal(out[j].At) {
			return out[i].At.After(out[j].At)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Server) listOperatorFiles(w http.ResponseWriter, r *http.Request) {
	files, err := s.readOperatorFiles()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取上传目录失败："+err.Error())
		return
	}
	views := make([]operatorFileView, 0, len(files))
	for _, rec := range files {
		data, err := os.ReadFile(filepath.Join(s.operatorFilesRoot(), rec.ID))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "上传文件读不到："+rec.ID)
			return
		}
		views = append(views, operatorFileViewOf(rec, data))
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": views})
}

// loadOperatorFile answers the request itself when the file is not there.
func (s *Server) loadOperatorFile(w http.ResponseWriter, r *http.Request) (operatorFile, []byte, bool) {
	id := r.PathValue("id")
	if !operatorFileID(id) {
		writeErr(w, http.StatusNotFound, "not found")
		return operatorFile{}, nil, false
	}
	raw, err := os.ReadFile(filepath.Join(s.operatorFilesRoot(), id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "not found")
		return operatorFile{}, nil, false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取上传记录失败："+err.Error())
		return operatorFile{}, nil, false
	}
	var rec operatorFile
	if err := json.Unmarshal(raw, &rec); err != nil || rec.ID != id {
		writeErr(w, http.StatusInternalServerError, "上传记录无法读取："+id)
		return operatorFile{}, nil, false
	}
	data, err := os.ReadFile(filepath.Join(s.operatorFilesRoot(), id))
	if errors.Is(err, os.ErrNotExist) {
		writeErr(w, http.StatusNotFound, "not found")
		return operatorFile{}, nil, false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取上传文件失败："+err.Error())
		return operatorFile{}, nil, false
	}
	return rec, data, true
}

func (s *Server) getOperatorFile(w http.ResponseWriter, r *http.Request) {
	rec, data, ok := s.loadOperatorFile(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, operatorFileViewOf(rec, data))
}

// operatorFileContent serves the bytes. The type is always octet-stream with
// an attachment disposition: an uploaded page never renders as a page on the
// console's origin.
func (s *Server) operatorFileContent(w http.ResponseWriter, r *http.Request) {
	rec, data, ok := s.loadOperatorFile(w, r)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": rec.Name}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) deleteOperatorFile(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	rec, _, ok := s.loadOperatorFile(w, r)
	if !ok {
		return
	}
	// The record goes first: a reader that finds neither answers 404, while a
	// record without its file would promise a file that is gone.
	if err := os.Remove(filepath.Join(s.operatorFilesRoot(), rec.ID+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "删除上传记录失败："+err.Error())
		return
	}
	if err := os.Remove(filepath.Join(s.operatorFilesRoot(), rec.ID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeErr(w, http.StatusInternalServerError, "删除上传文件失败："+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
