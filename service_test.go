package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func uploadForTest(t *testing.T, handler http.Handler, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "score.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/jobs", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestInterruptedJobRecovery(t *testing.T) {
	root := t.TempDir()
	s := newService(root, converter{})
	bad := uploadForTest(t, s.routes(), []byte("file with a misleading extension"))
	if bad.Code != http.StatusUnsupportedMediaType || len(s.slots) != 0 {
		t.Fatal(bad.Code, len(s.slots))
	}
	r := uploadForTest(t, s.routes(), example)
	if r.Code != http.StatusAccepted {
		t.Fatal(r.Code, r.Body.String())
	}
	var j job
	if err := json.Unmarshal(r.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, j.ID)
	j.Status = "processing"
	if err := saveJob(dir, j); err != nil {
		t.Fatal(err)
	}

	restarted := newService(root, converter{})
	if err := restarted.restore(); err != nil {
		t.Fatal(err)
	}
	if len(restarted.queue) != 1 {
		t.Fatal("expected job to be queued again")
	}
	recovered := <-restarted.queue
	if recovered.ID != j.ID || recovered.Status != "queued" {
		t.Fatal(recovered)
	}
	if _, err := os.Stat(filepath.Join(dir, "input.pdf")); err != nil {
		t.Fatal(err)
	}

	expired := time.Now().Add(-time.Minute)
	j.Status, j.Expires = "done", &expired
	if err := saveJob(dir, j); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	restarted.routes().ServeHTTP(w, httptest.NewRequest("GET", j.URL, nil))
	if w.Code != 404 {
		t.Fatalf("expired job: HTTP %d", w.Code)
	}
	if err := newService(root, converter{}).restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("expired job still on disk")
	}
}

func TestMultipleMovements(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"input.mvt10.xml", "input.mvt2.xml", "unrelated.xml"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := scoreExports(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || filepath.Base(files[0]) != "input.mvt2.xml" || filepath.Base(files[1]) != "input.mvt10.xml" {
		t.Fatal(files)
	}
}
