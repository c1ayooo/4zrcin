package pocs

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *Store) ServeCatalog(w http.ResponseWriter, r *http.Request) {
	if s == nil || s.Dir == "" {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "PoC 库未配置"})
		return
	}
	all, err := s.Catalog()
	if err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, matched, severities := Page(all, q.Get("q"), q.Get("severity"), offset, min(limit, 500))
	respond(w, http.StatusOK, map[string]any{
		"dir": s.Dir, "pocs": page, "total": len(all), "matched": matched, "severities": severities,
	})
}

var importOrigin = http.NewCrossOriginProtection()

func (s *Store) ServeImport(w http.ResponseWriter, r *http.Request, relativeRoot string) {
	if s == nil || s.Dir == "" {
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "PoC 库未配置"})
		return
	}
	if err := importOrigin.Check(r); err != nil {
		respond(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return
	}
	const maxUploadBytes = 32 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var res ImportResult
	var err error
	if contentType == "multipart/form-data" {
		res, err = s.importUpload(r)
	} else {
		res, err = s.importPath(r.Body, relativeRoot)
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			respond(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "上传总大小超过 32 MiB"})
			return
		}
		respond(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	respond(w, http.StatusOK, res)
}

func (s *Store) importPath(body io.Reader, relativeRoot string) (ImportResult, error) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		return ImportResult{}, err
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		return ImportResult{}, errors.New("需要模板文件或目录路径")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(relativeRoot, filepath.FromSlash(path))
	}
	return s.Import(path)
}

func (s *Store) importUpload(r *http.Request) (ImportResult, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return ImportResult{}, err
	}
	batch := catalogImport{rows: make(map[string]Poc)}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ImportResult{}, err
		}
		if part.FormName() != "files" || part.FileName() == "" {
			return ImportResult{}, errors.New("需要上传 YAML 文件")
		}
		batch.add(part.FileName(), part)
		if _, err := io.Copy(io.Discard, part); err != nil {
			return ImportResult{}, err
		}
	}
	if len(batch.rows) == 0 && batch.result.Skipped == 0 {
		return ImportResult{}, errors.New("需要上传 YAML 文件")
	}
	return s.saveImport(batch)
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
