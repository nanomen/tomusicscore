package main

import (
	"context"
	"embed"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

//go:embed web.html
var home []byte

//go:embed examples/melody.pdf
var example []byte

//go:embed examples/melody.png
var preview []byte

//go:embed editor.html
var editorPage []byte

//go:embed editor
var editorAssets embed.FS

//go:embed examples/melody.musicxml
var exampleXML []byte

//go:embed examples/guitar.musicxml
var guitarExampleXML []byte

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func run(ctx context.Context) error {
	root, err := filepath.Abs(setting("DATA_DIR", "./data"))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	// Both release names must lock the same inode when they share a jobs volume.
	lock, err := os.OpenFile(filepath.Join(root, ".partitura.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("каталог заданий занят другим экземпляром сервиса")
	}
	engine, err := newConverter()
	if err != nil {
		return err
	}
	// Check both engines before accepting uploads.
	checkCtx, cancelCheck := context.WithTimeout(ctx, 15*time.Second)
	err = exec.CommandContext(checkCtx, engine.python, "-c", "from PIL import Image; import verovio; verovio.toolkit()").Run()
	cancelCheck()
	if err != nil {
		return errors.New("для PYTHON_BIN нужны модули Pillow и Verovio")
	}

	versionCtx, cancelVersion := context.WithTimeout(ctx, 15*time.Second)
	cmd := exec.CommandContext(versionCtx, engine.audiveris, "-version")
	output, err := cmd.CombinedOutput()
	cancelVersion()
	if err != nil {
		log.Printf("Audiveris: %v\n%s", err, output)
		return errors.New("не удалось запустить Audiveris")
	}

	app := newService(root, engine)
	if err := app.restore(); err != nil {
		return err
	}
	listener, err := net.Listen("tcp", setting("LISTEN_ADDR", "127.0.0.1:3000"))
	if err != nil {
		return err
	}
	server := &http.Server{Handler: app.routes(), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 60 * time.Second}
	workCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var workerErr error
	wg.Add(3)
	go func() { defer wg.Done(); workerErr = app.worker(workCtx); stop() }()
	go func() { defer wg.Done(); app.sweep(workCtx) }()
	go func() {
		defer wg.Done()
		<-workCtx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			server.Close()
		}
	}()
	log.Printf("tomusicscore слушает %s", listener.Addr())
	err = server.Serve(listener)
	stop()
	wg.Wait()
	if workerErr != nil {
		return workerErr
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
