package live

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/taekwondodev/lavagna/internal/page"
	"github.com/taekwondodev/lavagna/internal/review"
)

const (
	maxSubmitBytes = 256 << 10
	maxCropBytes   = 10 << 20
	maxCropFiles   = 16
	shellCSP       = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data: blob:; connect-src 'self'; frame-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	frameCSP       = "sandbox allow-scripts; default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"
)

type outcome struct {
	cancelled bool
	result    review.Result
}

type reviewServer struct {
	host      string
	cap       string
	token     string
	bundle    *review.Bundle
	mu        sync.Mutex
	done      bool
	cropDir   string
	cropCount int
	crops     map[string]string // crop id -> absolute file path
	resultCh  chan outcome
}

func newReviewServer(host string, bundle *review.Bundle) *reviewServer {
	return &reviewServer{
		host:     host,
		cap:      secret(32),
		token:    secret(16),
		bundle:   bundle,
		crops:    map[string]string{},
		resultCh: make(chan outcome, 1),
	}
}

func (s *reviewServer) pageURL() string {
	return "http://" + s.host + "/s/" + s.cap + "/"
}

func (s *reviewServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /s/{cap}/{$}", s.capable(s.handleShell))
	mux.HandleFunc("GET /s/{cap}/assets/{file...}", s.capable(s.handleAsset))
	mux.HandleFunc("GET /s/{cap}/data", s.capable(s.handleData))
	mux.HandleFunc("GET /s/{cap}/visual/{id}", s.capable(s.handleVisual))
	mux.HandleFunc("POST /s/{cap}/crop", s.capable(s.handleCrop))
	mux.HandleFunc("POST /s/{cap}/submit", s.capable(s.handleSubmit))
	mux.HandleFunc("POST /s/{cap}/cancel", s.capable(s.handleCancel))
	mux.HandleFunc("GET /f/{key}/{file...}", s.handleFrame)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Host != s.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *reviewServer) capable(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !same(r.PathValue("cap"), s.cap) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *reviewServer) fromPage(w http.ResponseWriter, r *http.Request, mediaType string) bool {
	if r.Header.Get("Origin") != "http://"+s.host {
		refuse(w, http.StatusForbidden, "origin")
		return false
	}
	if !same(r.Header.Get("Lavagna-Token"), s.token) {
		refuse(w, http.StatusForbidden, "token")
		return false
	}
	if mediaType != "" {
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != mediaType {
			refuse(w, http.StatusUnsupportedMediaType, "content type")
			return false
		}
	}
	return true
}

func (s *reviewServer) handleShell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", shellCSP)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(page.Workbench)
}

func (s *reviewServer) handleAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	b, err := fs.ReadFile(page.Assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", page.ContentType(name))
	w.Write(b)
}

func (s *reviewServer) handleData(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusOK, struct {
		Token   string         `json:"token"`
		Payload review.Payload `json:"payload"`
	}{
		Token:   s.token,
		Payload: s.bundle.Payload,
	})
}

func (s *reviewServer) handleVisual(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	asset, ok := s.bundle.Assets[id]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'")
	w.Header().Set("Content-Type", asset.ContentType)
	w.Write(asset.Data)
}

func (s *reviewServer) handleFrame(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	name := strings.TrimPrefix(path.Clean("/"+r.PathValue("file")), "/")
	var fb *review.FrameBundle
	for _, candidate := range s.bundle.Frames {
		if same(candidate.Key, key) {
			fb = candidate
			break
		}
	}
	if fb == nil {
		http.NotFound(w, r)
		return
	}
	if name == "" || name == "." {
		name = fb.Entry
	}
	asset, ok := fb.Files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", frameCSP)
	w.Header().Set("Content-Type", asset.ContentType)
	w.Write(asset.Data)
}

func (s *reviewServer) handleCrop(w http.ResponseWriter, r *http.Request) {
	if !s.fromPage(w, r, "image/png") {
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCropBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		refuse(w, http.StatusRequestEntityTooLarge, "crop exceeds limit")
		return
	case err != nil:
		refuse(w, http.StatusBadRequest, "malformed crop")
		return
	}
	if http.DetectContentType(b) != "image/png" {
		refuse(w, http.StatusUnsupportedMediaType, "crop must be PNG")
		return
	}

	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		refuse(w, http.StatusConflict, "review already submitted")
		return
	}
	if s.cropCount >= maxCropFiles {
		s.mu.Unlock()
		refuse(w, http.StatusRequestEntityTooLarge, "too many crop images")
		return
	}
	if s.cropDir == "" {
		dir, err := os.MkdirTemp("", "lavagna-crops-")
		if err != nil {
			s.mu.Unlock()
			refuse(w, http.StatusInternalServerError, "cannot create crop directory")
			return
		}
		_ = os.Chmod(dir, 0o700)
		s.cropDir = dir
	}
	s.cropCount++
	id := fmt.Sprintf("pin-%d", s.cropCount)
	outPath := filepath.Join(s.cropDir, id+".png")
	if err := os.WriteFile(outPath, b, 0o600); err != nil {
		s.mu.Unlock()
		refuse(w, http.StatusInternalServerError, "cannot save crop")
		return
	}
	s.crops[id] = outPath
	s.mu.Unlock()

	reply(w, http.StatusCreated, struct {
		ID string `json:"id"`
	}{ID: id})
}

type submitBody struct {
	Verdict  string                            `json:"verdict"`
	Note     string                            `json:"note"`
	Diff     []review.DiffComment              `json:"diff"`
	Doc      []review.DocComment               `json:"doc"`
	Choices  map[string]string                 `json:"choices"`
	Visual   []review.VisualPin                `json:"visual"`
	Bench    []review.BenchComment             `json:"bench"`
	Pick     string                            `json:"pick"`
	Picks    map[string]string                 `json:"picks"`
	Findings map[string]review.FindingDecision `json:"findings"`
	ACs      map[string]string                 `json:"acs"`
}

func (s *reviewServer) handleSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.fromPage(w, r, "application/json") {
		return
	}
	var in submitBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSubmitBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		refuse(w, http.StatusBadRequest, "malformed review payload")
		return
	}
	if dec.Decode(&json.RawMessage{}) != io.EOF {
		refuse(w, http.StatusBadRequest, "trailing data")
		return
	}

	switch in.Verdict {
	case "approve", "changes", "comment":
	default:
		refuse(w, http.StatusBadRequest, "invalid verdict")
		return
	}

	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		refuse(w, http.StatusConflict, "already submitted")
		return
	}

	// Resolve crop IDs to host paths only for crops uploaded in this session.
	usedCrops := map[string]bool{}
	resolvedVisual := make([]review.VisualPin, 0, len(in.Visual))
	for _, pin := range in.Visual {
		if strings.TrimSpace(pin.Comment) == "" {
			continue
		}
		if pin.Crop != "" {
			if abs, ok := s.crops[pin.Crop]; ok {
				usedCrops[pin.Crop] = true
				pin.Crop = abs
			} else {
				pin.Crop = ""
			}
		}
		resolvedVisual = append(resolvedVisual, pin)
	}

	// Remove any orphaned crop files (e.g. from deleted pins), or the entire temp dir if none are referenced.
	cropDir := s.cropDir
	var orphanPaths []string
	if cropDir != "" {
		if len(usedCrops) == 0 {
			s.cropDir = ""
		} else {
			for id, p := range s.crops {
				if !usedCrops[id] {
					orphanPaths = append(orphanPaths, p)
				}
			}
		}
	}

	res := buildCompactResult(in, resolvedVisual)
	s.done = true
	s.mu.Unlock()

	if cropDir != "" && len(usedCrops) == 0 {
		_ = os.RemoveAll(cropDir)
	} else {
		for _, p := range orphanPaths {
			_ = os.Remove(p)
		}
	}

	reply(w, http.StatusOK, map[string]bool{"ok": true})
	select {
	case s.resultCh <- outcome{result: res}:
	default:
	}
}

func (s *reviewServer) handleCancel(w http.ResponseWriter, r *http.Request) {
	if !s.fromPage(w, r, "") {
		return
	}
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		refuse(w, http.StatusConflict, "already completed")
		return
	}
	s.done = true
	cropDir := s.cropDir
	s.mu.Unlock()
	if cropDir != "" {
		_ = os.RemoveAll(cropDir)
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true})
	select {
	case s.resultCh <- outcome{cancelled: true}:
	default:
	}
}

func buildCompactResult(in submitBody, visual []review.VisualPin) review.Result {
	res := review.Result{
		Lavagna: "review",
		Verdict: in.Verdict,
		Note:    strings.TrimSpace(in.Note),
		Pick:    strings.TrimSpace(in.Pick),
	}
	for _, c := range in.Diff {
		c.Comment = strings.TrimSpace(c.Comment)
		if c.Comment == "" {
			continue
		}
		if c.Tag == "fix" {
			c.Tag = "" // default tag omitted for token economy
		}
		res.Diff = append(res.Diff, c)
	}
	for _, c := range in.Doc {
		c.Comment = strings.TrimSpace(c.Comment)
		if c.Comment == "" {
			continue
		}
		if c.Tag == "fix" {
			c.Tag = ""
		}
		res.Doc = append(res.Doc, c)
	}
	for _, c := range in.Bench {
		c.Comment = strings.TrimSpace(c.Comment)
		if c.Comment == "" {
			continue
		}
		if c.Tag == "fix" {
			c.Tag = ""
		}
		res.Bench = append(res.Bench, c)
	}
	if len(in.Picks) > 0 {
		clean := map[string]string{}
		for k, v := range in.Picks {
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			if k != "" && v != "" {
				clean[k] = v
			}
		}
		if len(clean) > 0 {
			res.Picks = clean
		}
	}
	if len(in.Choices) > 0 {
		clean := map[string]string{}
		for k, v := range in.Choices {
			if strings.TrimSpace(v) != "" {
				clean[k] = strings.TrimSpace(v)
			}
		}
		if len(clean) > 0 {
			res.Choices = clean
		}
	}
	if len(visual) > 0 {
		for i := range visual {
			if visual[i].Tag == "fix" {
				visual[i].Tag = ""
			}
		}
		res.Visual = visual
	}
	if len(in.Findings) > 0 {
		clean := map[string]review.FindingDecision{}
		for k, v := range in.Findings {
			if v.Decision != "" {
				v.Note = strings.TrimSpace(v.Note)
				clean[k] = v
			}
		}
		if len(clean) > 0 {
			res.Findings = clean
		}
	}
	if len(in.ACs) > 0 {
		clean := map[string]string{}
		for k, v := range in.ACs {
			if v == "pass" || v == "fail" || v == "na" {
				clean[k] = v
			}
		}
		if len(clean) > 0 {
			res.ACs = clean
		}
	}
	return res
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}

func refuse(w http.ResponseWriter, status int, message string) {
	reply(w, status, struct {
		Error string `json:"error"`
	}{message})
}

func same(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func secret(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
