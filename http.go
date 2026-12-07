package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxFileSize = 25 << 20

func (s *service) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(home)
	})
	mux.HandleFunc("GET /editor", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; worker-src 'self'; object-src 'none'; base-uri 'none'")
		w.Write(editorPage)
	})
	assets, err := fs.Sub(editorAssets, "editor")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /editor-assets/", http.StripPrefix("/editor-assets/", http.FileServerFS(assets)))
	mux.HandleFunc("GET /examples/guitar.musicxml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.recordare.musicxml+xml")
		w.Write(guitarExampleXML)
	})
	mux.HandleFunc("GET /examples/melody.musicxml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.recordare.musicxml+xml")
		w.Write(exampleXML)
	})
	mux.HandleFunc("GET /examples/melody.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		w.Write(example)
	})
	mux.HandleFunc("GET /examples/melody.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(preview)
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { reply(w, 200, map[string]string{"status": "ok"}) })
	mux.HandleFunc("POST /v1/jobs", s.upload)
	mux.HandleFunc("GET /v1/jobs/{id}", s.result)
	mux.HandleFunc("GET /v1/jobs/{id}/files/{name}", s.result)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/editor-assets/vendor/") {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(data)
}

func problem(w http.ResponseWriter, code int, message string) {
	reply(w, code, map[string]string{"error": message})
}

func (s *service) upload(w http.ResponseWriter, r *http.Request) {
	format := r.URL.Query().Get("format")
	if format != "" && format != "musicxml" {
		problem(w, 400, "Поддерживается параметр format=musicxml.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFileSize+(1<<20))
	reader, err := r.MultipartReader()
	if err != nil {
		problem(w, 400, "Ожидается multipart/form-data с файлом в поле file.")
		return
	}
	select {
	case s.slots <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "30")
		problem(w, 429, "Очередь занята. Попробуйте позже.")
		return
	}
	committed := false
	defer func() {
		if !committed {
			<-s.slots
		}
	}()
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		internalError(w, err)
		return
	}
	id := hex.EncodeToString(random[:])
	stage := filepath.Join(s.root, ".upload-"+id)
	if err = os.Mkdir(stage, 0700); err != nil {
		internalError(w, err)
		return
	}
	defer os.RemoveAll(stage)
	part, err := reader.NextPart()
	if err != nil {
		uploadError(w, err)
		return
	}
	if part.FormName() != "file" || part.FileName() == "" {
		problem(w, 400, "Передайте один файл в поле file.")
		return
	}
	if code, err := storeUpload(part, stage); err != nil {
		if code == 500 {
			internalError(w, err)
		} else {
			problem(w, code, err.Error())
		}
		return
	}
	if _, err = reader.NextPart(); err != io.EOF {
		if err != nil {
			uploadError(w, err)
		} else {
			problem(w, 400, "Передайте один файл в поле file.")
		}
		return
	}
	j := job{MusicXMLOnly: format == "musicxml" || s.engine.python == "", ID: id, Status: "queued", Created: time.Now().UTC(), URL: "/v1/jobs/" + id}
	if err = saveJob(stage, j); err != nil {
		internalError(w, err)
		return
	}
	if err = os.Rename(stage, filepath.Join(s.root, id)); err != nil {
		internalError(w, err)
		return
	}
	committed = true
	s.queue <- j
	w.Header().Set("Location", j.URL)
	w.Header().Set("Retry-After", "2")
	reply(w, 202, j)
}

func storeUpload(part *multipart.Part, dir string) (int, error) {
	src := bufio.NewReader(part)
	header, err := src.Peek(512)
	if err != nil && err != io.EOF {
		return 400, errors.New("Не удалось прочитать загрузку.")
	}
	ext := map[string]string{"application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png"}[http.DetectContentType(header)]
	if ext == "" {
		return 415, errors.New("Поддерживаются PDF, JPEG и PNG.")
	}
	dst, err := os.OpenFile(filepath.Join(dir, "input"+ext), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 500, err
	}
	n, err := io.Copy(dst, io.LimitReader(src, maxFileSize+1))
	closeErr := dst.Close()
	var limit *http.MaxBytesError
	if errors.As(err, &limit) || n > maxFileSize {
		return 413, errors.New("Файл превышает 25 МиБ.")
	}
	if closeErr != nil {
		return 500, closeErr
	}
	if err != nil {
		var diskErr *os.PathError
		if errors.As(err, &diskErr) {
			return 500, err
		}
		return 400, errors.New("Передача файла прервана.")
	}
	return 0, nil
}

func uploadError(w http.ResponseWriter, err error) {
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		problem(w, 413, "Превышен лимит загрузки.")
		return
	}
	problem(w, 400, "Некорректная загрузка. Передайте файл в поле file.")
}

func internalError(w http.ResponseWriter, err error) {
	log.Printf("хранилище: %v", err)
	problem(w, 500, "Не удалось обратиться к хранилищу.")
}

func (s *service) result(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !jobID.MatchString(id) {
		problem(w, 404, "Задание не найдено.")
		return
	}
	dir := filepath.Join(s.root, id)
	j, err := readJob(dir)
	if errors.Is(err, os.ErrNotExist) || (j.Expires != nil && !time.Now().Before(*j.Expires)) {
		problem(w, 404, "Задание не найдено или срок хранения истёк.")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	name := r.PathValue("name")
	if name == "" {
		if j.Expires == nil {
			w.Header().Set("Retry-After", "2")
		}
		reply(w, 200, j)
		return
	}
	for _, f := range j.Files {
		if j.Status == "done" && name == f.Name {
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
			if f.Format == "midi" {
				w.Header().Set("Content-Type", "audio/midi")
			} else {
				w.Header().Set("Content-Type", "application/vnd.recordare.musicxml+xml")
			}
			http.ServeFile(w, r, filepath.Join(dir, "result", name))
			return
		}
	}
	problem(w, 404, "Файл недоступен.")
}
