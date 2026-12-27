package live

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/taekwondodev/lavagna/internal/review"
	"github.com/taekwondodev/lavagna/internal/rex"
)

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

const (
	exitOK      = 0
	exitError   = 1
	exitInvalid = 2
)

// Options configures execution environment for one-shot review runs.
type Options struct {
	Getenv func(string) string
	Out    io.Writer
	Err    io.Writer
	Within time.Duration
}

func encodeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

func emit(w io.Writer, code int, value any) int {
	if err := encodeJSON(w, value); err != nil {
		fmt.Fprintln(w, `{"lavagna":"error","message":"result encoding failed"}`)
		return exitError
	}
	return code
}

// Usage writes a structured invalid-usage JSON line and returns exit code 2.
func Usage(w io.Writer, msg string) int {
	return emit(w, exitInvalid, struct {
		Lavagna string `json:"lavagna"`
		Message string `json:"message"`
	}{"invalid", msg})
}

// Run loads the requested review artifacts, serves the one-shot browser workbench,
// waits for submit / cancel / timeout, emits one compact JSON line, and exits cleanly.
func Run(req review.Request, opts Options) int {
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}

	bundle, err := review.Load(req)
	if err != nil {
		return Usage(opts.Out, err.Error())
	}
	if bundle.Cleanup != nil {
		defer bundle.Cleanup()
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return emit(opts.Out, exitError, struct {
			Lavagna string `json:"lavagna"`
			Message string `json:"message"`
		}{"error", err.Error()})
	}
	host := ln.Addr().String()
	srv := newReviewServer(host, bundle)
	hs := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler:           srv.handler(),
	}
	go func() { _ = hs.Serve(ln) }()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = hs.Shutdown(ctx)
	}()

	errw := &syncWriter{w: opts.Err}
	pageURL := srv.pageURL()
	fmt.Fprintf(errw, "lavagna: %s\n", pageURL)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	target := rex.Capture(opts.Getenv)
	var panelID string
	bgCtx, bgCancel := context.WithCancel(ctx)
	var bgWG sync.WaitGroup
	defer func() {
		stop()
		bgCancel()
		bgWG.Wait()
		if target != nil {
			closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer closeCancel()
			_ = target.Close(closeCtx, pageURL, panelID)
		}
	}()

	bgWG.Add(1)
	go func() {
		defer bgWG.Done()
		panelID = reveal(bgCtx, opts.Getenv, errw, pageURL, string(req.Mode), target)
	}()

	var timeoutCh <-chan time.Time
	if opts.Within > 0 {
		timer := time.NewTimer(opts.Within)
		defer timer.Stop()
		timeoutCh = timer.C
	}

	select {
	case out := <-srv.resultCh:
		// Give the browser a brief beat to finish reading the 200 OK response before shutdown.
		time.Sleep(40 * time.Millisecond)
		if out.cancelled {
			return emit(opts.Out, exitOK, struct {
				Lavagna string `json:"lavagna"`
			}{"cancelled"})
		}
		return emit(opts.Out, exitOK, out.result)
	case <-timeoutCh:
		cleanupCrops(srv)
		return emit(opts.Out, exitOK, struct {
			Lavagna string `json:"lavagna"`
		}{"timeout"})
	case <-ctx.Done():
		cleanupCrops(srv)
		return emit(opts.Out, exitOK, struct {
			Lavagna string `json:"lavagna"`
		}{"cancelled"})
	}
}

func cleanupCrops(srv *reviewServer) {
	srv.mu.Lock()
	dir := srv.cropDir
	srv.done = true
	srv.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}
