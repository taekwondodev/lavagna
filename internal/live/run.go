package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/taekwondodev/lavagna/internal/conversation"
	"github.com/taekwondodev/lavagna/internal/harness"
	"github.com/taekwondodev/lavagna/internal/rex"
	"github.com/taekwondodev/lavagna/internal/round"
)

const (
	revealGrace    = 2 * time.Second
	closeGrace     = 3 * time.Second
	closeIdleGrace = 1500 * time.Millisecond
	drainGrace     = time.Second
	newConnGrace   = 50 * time.Millisecond
	busyGrace      = 2 * time.Second
)

const (
	exitOK      = 0
	exitError   = 1
	exitInvalid = 2
	exitBusy    = 3
)

func encodeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(value)
}

func result(w io.Writer, code int, line any) int {
	if encodeJSON(w, line) != nil {
		fmt.Fprintln(w, `{"lavagna":"error","message":"result encoding failed"}`)
		return exitError
	}
	return code
}

func invalid(w io.Writer, errs ...string) int {
	const maxErrors = 8
	more := max(0, len(errs)-maxErrors)
	shown := make([]string, 0, min(len(errs), maxErrors))
	for _, err := range errs[:min(len(errs), maxErrors)] {

		original := err
		if len(err) > 380 {
			cut := 380
			for cut > 0 && !utf8.RuneStart(err[cut]) {
				cut--
			}
			err = err[:cut]
		}
		for encodedLen(err) > 380 && len(err) > 0 {
			_, size := utf8.DecodeLastRuneInString(err)
			if size <= 0 {
				break
			}
			err = err[:len(err)-size]
		}
		if err != original {
			err += "..."
		}
		shown = append(shown, err)
	}
	return result(w, exitInvalid, struct {
		Lavagna string   `json:"lavagna"`
		Errors  []string `json:"errors"`
		More    int      `json:"more,omitempty"`
	}{"invalid", shown, more})
}

func failure(w io.Writer, err error) int {
	return result(w, exitError, struct {
		Lavagna string `json:"lavagna"`
		Message string `json:"message"`
	}{"error", err.Error()})
}

func busy(w io.Writer, c conversation.Conversation) int {
	deadline := time.Now().Add(busyGrace)
	for {
		if st, err := conversation.Peek(c); err == nil && st.Live != "" {
			return result(w, exitBusy, struct {
				Lavagna string `json:"lavagna"`
				Round   string `json:"round"`
			}{"busy", st.RoundID()})
		}
		if time.Now().After(deadline) {
			return failure(w, errors.New("another lavagna call holds this conversation"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func Usage(out io.Writer, usage string) int { return invalid(out, usage) }

func bound(getenv func(string) string) (harness.Harness, conversation.Conversation, error) {
	h, err := harness.Resolve(getenv, ownerExecutable)
	if err != nil {
		return h, conversation.Conversation{}, err
	}
	c, err := conversation.For(h.Identity())
	return h, c, err
}

func Check(getenv func(string) string, out io.Writer) int {
	_, c, err := bound(getenv)
	if err != nil {
		return invalid(out, err.Error())
	}
	conversation.Sweep(c, time.Now())
	return result(out, exitOK, struct {
		Lavagna string `json:"lavagna"`
	}{"ready"})
}

func RoundHelp(out io.Writer, topic string) int {
	switch topic {
	case "":
		io.WriteString(out, round.Help)
	case "grammar":
		io.WriteString(out, round.Grammar)
	default:
		return invalid(out, "unknown help topic; use: lavagna round --help [grammar]")
	}
	return exitOK
}

func input(src io.Reader, dir string) ([]byte, []round.File, []string) {
	if dir != "" {
		d, errs := round.Load(dir)
		if errs != nil {
			return nil, nil, errs
		}
		return d.Source, d.Files, nil
	}
	b, err := io.ReadAll(io.LimitReader(src, round.MaxBytes+1))
	if err != nil {
		return nil, nil, []string{"round.md: " + err.Error()}
	}
	return b, nil, nil
}

func record(errw io.Writer, lease *conversation.Lease, st conversation.State) {
	if err := lease.Save(st); err != nil {
		fmt.Fprintf(errw, "lavagna: cannot record the delivery stage (%v); the next round cannot tell the page how this one ended\n", err)
	}
}

func Close(getenv func(string) string, out io.Writer) int {
	_, c, err := bound(getenv)
	if err != nil {
		return invalid(out, err.Error())
	}
	conversation.Sweep(c, time.Now())
	lease, err := conversation.Acquire(c)
	if errors.Is(err, conversation.ErrBusy) {
		return busy(out, c)
	}
	if err != nil {
		return failure(out, err)
	}
	page := "not-connected"
	if st, err := lease.Load(); err == nil && st.Origin != nil {
		st.Live = ""
		lease.Save(st)
		page = showClosed(c, *st.Origin)
	}
	if err := lease.Discard(); err != nil {
		return failure(out, err)
	}
	return result(out, exitOK, struct {
		Lavagna string `json:"lavagna"`
		Page    string `json:"page"`
	}{"closed", page})
}

func showClosed(c conversation.Conversation, origin conversation.Origin) string {
	ln := take(c.Relay())
	waitSeen := closeGrace
	if ln == nil {
		var err error
		if ln, err = net.Listen("tcp", origin.Host()); err != nil {
			return "not-connected"
		}
		waitSeen = closeIdleGrace
	}
	srv := newClose(origin)
	h := listen(srv, ln)
	defer h.stop()
	seenTimer := time.NewTimer(waitSeen)
	defer seenTimer.Stop()
	select {
	case <-srv.seen:
		cleanTimer := time.NewTimer(closeGrace)
		defer cleanTimer.Stop()
		select {
		case <-srv.cleaned:
			return "cleaned"
		case <-cleanTimer.C:
			return "unconfirmed"
		}
	case <-seenTimer.C:
		return "not-connected"
	}
}

func bind(c conversation.Conversation, recorded *conversation.Origin) (net.Listener, conversation.Origin, bool, error) {
	if recorded != nil {
		if ln := take(c.Relay()); ln != nil {
			return ln, *recorded, false, nil
		}
		ln, err := net.Listen("tcp", recorded.Host())
		if err == nil {
			return ln, *recorded, false, nil
		}
		if !errors.Is(err, syscall.EADDRINUSE) {
			return nil, conversation.Origin{}, false, err
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, conversation.Origin{}, false, err
	}
	origin := conversation.Origin{Port: ln.Addr().(*net.TCPAddr).Port, Cap: conversation.Secret(32)}
	return ln, origin, true, nil
}

func reveal(ctx context.Context, getenv func(string) string, errw io.Writer, url string, fresh bool, seen <-chan struct{}, target *rex.Target) {
	if !fresh {
		select {
		case <-seen:
			return
		case <-ctx.Done():
			return
		case <-time.After(revealGrace):
		}
	}
	if ctx.Err() != nil {
		return
	}
	if target != nil {
		openCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		if err := target.Open(openCtx, url, false); err != nil && ctx.Err() == nil {
			fmt.Fprintf(errw, "lavagna: cannot open the Rex panel (%v); fix Rex or terminal-browser, or set BROWSER\n", err)
		}
		return
	}
	cmd := exec.Command("open", url)
	if raw := strings.TrimSpace(getenv("BROWSER")); raw != "" {
		if info, err := os.Stat(raw); err == nil && !info.IsDir() {
			cmd = exec.Command(raw, url)
		} else if browser := strings.Fields(raw); len(browser) > 0 {
			cmd = exec.Command(browser[0], append(browser[1:], url)...)
		}
	}
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(errw, "lavagna: cannot open the page (%v); open %s\n", err, url)
		return
	}
	go cmd.Wait()
}

type holding struct {
	srv      *server
	hs       *http.Server
	ln       net.Listener
	served   chan struct{}
	mu       sync.Mutex
	conns    map[net.Conn]http.ConnState
	stopping bool
	drained  chan struct{}
	once     sync.Once
}

func listen(srv *server, ln net.Listener) *holding {
	h := &holding{
		srv:     srv,
		ln:      ln,
		served:  make(chan struct{}),
		conns:   map[net.Conn]http.ConnState{},
		drained: make(chan struct{}),
	}
	page := srv.handler()
	h.hs = &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			page.ServeHTTP(w, r)
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
		}),
		ConnState: func(c net.Conn, state http.ConnState) {
			h.mu.Lock()
			switch state {
			case http.StateNew, http.StateActive, http.StateIdle:
				h.conns[c] = state
			case http.StateHijacked, http.StateClosed:
				delete(h.conns, c)
			}
			empty := h.stopping && len(h.conns) == 0
			h.mu.Unlock()
			if empty {
				h.once.Do(func() { close(h.drained) })
			}
		},
	}
	h.hs.SetKeepAlivesEnabled(false)
	go func() {
		h.hs.Serve(ln)
		close(h.served)
	}()
	return h
}

func (h *holding) stop() {
	h.srv.stop()
	h.ln.Close()
	<-h.served
	h.mu.Lock()
	h.stopping = true
	empty := len(h.conns) == 0
	hasIdleOrNew := false
	for _, st := range h.conns {
		if st == http.StateNew || st == http.StateIdle {
			hasIdleOrNew = true
			break
		}
	}
	h.mu.Unlock()
	if empty {
		h.once.Do(func() { close(h.drained) })
	}
	if hasIdleOrNew {
		closeNew := time.AfterFunc(newConnGrace, func() {
			h.mu.Lock()
			var stale []net.Conn
			for c, st := range h.conns {
				if st == http.StateNew || st == http.StateIdle {
					stale = append(stale, c)
				}
			}
			h.mu.Unlock()
			for _, c := range stale {
				c.Close()
			}
		})
		defer closeNew.Stop()
	}
	timer := time.NewTimer(drainGrace)
	defer timer.Stop()
	select {
	case <-h.drained:
	case <-timer.C:
	}
	h.hs.Close()
}
