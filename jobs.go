package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	queueLimit = 8
	retention  = 24 * time.Hour
	jobTimeout = 15 * time.Minute
)

var jobID = regexp.MustCompile("^[0-9a-f]{32}$")

type artifact struct {
	Format string `json:"format"`
	Name   string `json:"name"`
	URL    string `json:"url"`
}

type job struct {
	MusicXMLOnly bool       `json:"musicxml_only,omitempty"`
	ID           string     `json:"id"`
	Status       string     `json:"status"`
	URL          string     `json:"status_url"`
	Created      time.Time  `json:"created_at"`
	Expires      *time.Time `json:"expires_at,omitempty"`
	Files        []artifact `json:"files,omitempty"`
	Warning      string     `json:"warning,omitempty"`
	Error        string     `json:"error,omitempty"`
}

type service struct {
	root   string
	engine converter
	queue  chan job
	slots  chan struct{} // Counts uploads, pending jobs and the active worker.
}

func newService(root string, engine converter) *service {
	return &service{root: root, engine: engine, queue: make(chan job, queueLimit), slots: make(chan struct{}, queueLimit)}
}

func readJob(dir string) (job, error) {
	var j job
	b, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if err == nil {
		err = json.Unmarshal(b, &j)
	}
	return j, err
}

func saveJob(dir string, j job) error {
	data, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "status.tmp")
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "status.json"))
}

func (s *service) restore() error {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return err
	}
	var pending []job
	for _, entry := range entries {
		id := entry.Name()
		dir := filepath.Join(s.root, id)
		if entry.IsDir() && strings.HasPrefix(id, ".upload-") && jobID.MatchString(strings.TrimPrefix(id, ".upload-")) {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			continue
		}
		if !entry.IsDir() || !jobID.MatchString(id) {
			continue
		}
		j, err := readJob(dir)
		if err != nil {
			return fmt.Errorf("задание %s: %w", id, err)
		}
		if j.ID != id {
			return fmt.Errorf("некорректный ID в %s", dir)
		}
		switch j.Status {
		case "queued", "processing":
			j.Status = "queued"
			if err := saveJob(dir, j); err != nil {
				return err
			}
			pending = append(pending, j)
		case "done", "failed":
			if err := cleanInput(dir); err != nil {
				return err
			}
			if j.Expires != nil && time.Now().After(*j.Expires) {
				if err := os.RemoveAll(dir); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("неизвестное состояние задания %s", id)
		}
	}
	sort.Slice(pending, func(a, b int) bool { return pending[a].Created.Before(pending[b].Created) })
	if len(pending) > queueLimit {
		return fmt.Errorf("на диске больше %d незавершённых заданий", queueLimit)
	}
	for _, j := range pending {
		s.slots <- struct{}{}
		s.queue <- j
	}
	return nil
}

// Only delete the source after the final status has been committed.
// A stopped or interrupted worker can then repeat the conversion on restart.
func cleanInput(dir string) error {
	for _, name := range []string{"work", "input.pdf", "input.jpg", "input.png"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) worker(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case j := <-s.queue:
			if ctx.Err() != nil {
				return nil
			}
			dir := filepath.Join(s.root, j.ID)
			j.Status = "processing"
			if err := saveJob(dir, j); err != nil {
				return err
			}
			timed, cancel := context.WithTimeout(ctx, jobTimeout)
			files, warning, err := s.engine.convert(timed, dir, j.URL, j.MusicXMLOnly)
			timedOut := timed.Err() == context.DeadlineExceeded
			cancel()
			if ctx.Err() != nil {
				return nil
			}
			j.Status = "done"
			j.Files, j.Warning = files, warning
			if err != nil {
				j.Status = "failed"
				j.Error = err.Error()
				if timedOut {
					j.Error = "Истекло время распознавания. Попробуйте загрузить меньше страниц."
				}
				log.Printf("задание %s: %s", j.ID, j.Error)
			}
			expires := time.Now().UTC().Add(retention)
			j.Expires = &expires
			if err := saveJob(dir, j); err != nil {
				return err
			}
			if err := cleanInput(dir); err != nil {
				return err
			}
			<-s.slots
		}
	}
}

func (s *service) sweep(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			entries, err := os.ReadDir(s.root)
			if err != nil {
				log.Printf("очистка: %v", err)
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || !jobID.MatchString(e.Name()) {
					continue
				}
				dir := filepath.Join(s.root, e.Name())
				j, err := readJob(dir)
				if err == nil && j.Expires != nil && now.After(*j.Expires) {
					if err := os.RemoveAll(dir); err != nil {
						log.Printf("очистка: %v", err)
					}
				}
			}
		}
	}
}
