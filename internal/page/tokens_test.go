package page

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type rgba struct{ r, g, b, a float64 }

var (
	tokenRE    = regexp.MustCompile(`--([a-z0-9-]+):\s*([^;]+);`)
	themeStart = map[string]string{
		"light": ":root {",
		"dark":  ":root[data-theme=\"dark\"] {",
	}
)

func readCSS(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("assets/workbench.css")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// themeTokens returns the custom properties declared in one theme block.
func themeTokens(t *testing.T, css, theme string) map[string]string {
	t.Helper()
	start := strings.Index(css, themeStart[theme])
	if start < 0 {
		t.Fatalf("theme block %q not found", theme)
	}
	end := strings.Index(css[start:], "\n}")
	block := css[start : start+end]
	out := map[string]string{}
	for _, m := range tokenRE.FindAllStringSubmatch(block, -1) {
		out[m[1]] = strings.TrimSpace(m[2])
	}
	return out
}

func parseColor(t *testing.T, s string) rgba {
	t.Helper()
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		v, err := strconv.ParseUint(h, 16, 32)
		if err != nil || len(h) != 6 {
			t.Fatalf("bad hex color %q", s)
		}
		return rgba{float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff), 1}
	}
	if strings.HasPrefix(s, "rgba(") || strings.HasPrefix(s, "rgb(") {
		inner := s[strings.Index(s, "(")+1 : strings.LastIndex(s, ")")]
		parts := strings.Split(inner, ",")
		c := rgba{a: 1}
		vals := []*float64{&c.r, &c.g, &c.b, &c.a}
		for i, p := range parts {
			v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil || i > 3 {
				t.Fatalf("bad rgb color %q", s)
			}
			*vals[i] = v
		}
		return c
	}
	t.Fatalf("unsupported color %q", s)
	return rgba{}
}

func over(fg, bg rgba) rgba {
	return rgba{fg.r*fg.a + bg.r*(1-fg.a), fg.g*fg.a + bg.g*(1-fg.a), fg.b*fg.a + bg.b*(1-fg.a), 1}
}

func linear(v float64) float64 {
	v /= 255
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func luminance(c rgba) float64 {
	return 0.2126*linear(c.r) + 0.7152*linear(c.g) + 0.0722*linear(c.b)
}

func contrast(a, b rgba) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// chroma returns the OKLCH chroma of an opaque sRGB color.
func chroma(c rgba) float64 {
	r, g, b := linear(c.r), linear(c.g), linear(c.b)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	A := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	B := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	return math.Hypot(A, B)
}

// Text pairs need 4.5:1; translucent tokens are composited over --surface.
var textPairs = [][2]string{
	{"ink", "bg"}, {"ink", "surface"}, {"ink", "surface-2"}, {"ink", "surface-hover"},
	{"muted", "bg"}, {"muted", "surface"}, {"muted", "surface-2"}, {"muted", "surface-hover"}, {"muted", "hunk-bg"},
	{"accent", "surface"}, {"accent", "surface-2"}, {"accent", "accent-soft"},
	{"on-accent", "accent"}, {"on-accent", "accent-hover"},
	{"warn", "surface"}, {"warn", "surface-2"}, {"warn", "warn-soft"}, {"on-warn", "warn-fill"},
	{"danger", "surface"}, {"danger", "danger-soft"},
	{"add-ink", "surface"}, {"add-ink", "surface-2"}, {"add-ink", "add-gutter"}, {"add-ink", "add-bg"},
	{"del-ink", "surface"}, {"del-ink", "surface-2"}, {"del-ink", "del-gutter"}, {"del-ink", "del-bg"},
	{"hunk-ink", "hunk-bg"},
	{"ink", "add-bg"}, {"ink", "del-bg"}, {"ink", "select-bg"}, {"ink", "accent-soft"}, {"ink", "warn-soft"},
	{"toast-ink", "toast-bg"}, {"toast-action", "toast-bg"},
	{"surface", "ink"}, // diagram badge numbers
}

// Non-text pairs (control boundaries, focus ring, state markers) need 3:1.
var nonTextPairs = [][2]string{
	{"line-strong", "surface"}, {"line-strong", "surface-2"}, {"line-strong", "bg"},
	{"accent", "surface"}, {"accent", "surface-2"}, {"accent", "bg"}, {"accent", "surface-hover"},
	{"warn-line", "surface"}, {"warn-line", "surface-2"},
}

var neutralTokens = []string{
	"bg", "surface", "surface-2", "surface-hover", "ink", "muted",
	"line", "line-soft", "line-strong", "hunk-bg", "hunk-ink",
}

func TestThemeTokensMeetContrastTargets(t *testing.T) {
	css := readCSS(t)
	pairs := append([][2]string{}, textPairs...)
	for _, h := range []string{"hl-k", "hl-s", "hl-c", "hl-n", "hl-l", "hl-f"} {
		for _, bg := range []string{"surface", "surface-2", "add-bg", "del-bg", "select-bg"} {
			pairs = append(pairs, [2]string{h, bg})
		}
	}
	for theme := range themeStart {
		tok := themeTokens(t, css, theme)
		if theme == "dark" {
			// The dark block overrides only colors; inherit anything else from light.
			for k, v := range themeTokens(t, css, "light") {
				if _, ok := tok[k]; !ok {
					tok[k] = v
				}
			}
		}
		surface := parseColor(t, tok["surface"])
		get := func(name string) rgba {
			v, ok := tok[name]
			if !ok {
				t.Fatalf("%s: token --%s missing", theme, name)
			}
			c := parseColor(t, v)
			if c.a < 1 {
				c = over(c, surface)
			}
			return c
		}
		check := func(list [][2]string, min float64, kind string) {
			for _, p := range list {
				if r := contrast(get(p[0]), get(p[1])); r < min {
					t.Errorf("%s %s: --%s on --%s = %.2f:1, want >= %.1f:1", theme, kind, p[0], p[1], r, min)
				}
			}
		}
		check(pairs, 4.5, "text")
		check(nonTextPairs, 3, "non-text")
		for _, name := range neutralTokens {
			if c := chroma(get(name)); c > 0.01 {
				t.Errorf("%s: neutral --%s has OKLCH chroma %.4f, want <= 0.01", theme, name, c)
			}
		}
	}
}

func TestRiskStylesNeverUseDangerColor(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(readCSS(t), "")
	rule := regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	for _, m := range rule.FindAllStringSubmatch(css, -1) {
		sel, body := m[1], m[2]
		if !strings.Contains(body, "var(--danger") && !strings.Contains(body, "var(--del-") {
			continue
		}
		for _, risky := range []string{"critical", "risk", "drift", "sev-", "finding", "signal"} {
			if strings.Contains(sel, risky) {
				t.Errorf("selector %q uses a danger or deletion color; risk and critical styles use --warn tokens", strings.TrimSpace(sel))
			}
		}
	}
}

// Colors live in the :root theme blocks so both themes stay in sync. The only
// raw colors allowed are the visual canvas backdrops and pins, which must look
// the same in either theme because they frame the artifact under review.
func TestColorsComeFromThemeTokens(t *testing.T) {
	css := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(readCSS(t), "")
	rule := regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	raw := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?|oklch|oklab|lab|lch|color)\(|:\s*(?:red|white|black)\b`)
	canvas := regexp.MustCompile(`\.(?:vis-stage-scroll\.bg-|vis-frame|pin-dot|slider-handle)`)
	for _, m := range rule.FindAllStringSubmatch(css, -1) {
		sel := strings.TrimSpace(m[1])
		if strings.HasPrefix(sel, ":root") || canvas.MatchString(sel) {
			continue
		}
		if hit := raw.FindString(m[2]); hit != "" {
			t.Errorf("selector %q uses raw color %q; use a theme token", sel, hit)
		}
	}
}

// Italian UI words that must not reach the English-only workbench.
var italianWords = []string{
	"Annulla", "Invia", "Approva", "Commenta", "Riga", "Righe", "Chiudi", "Caricamento",
	"Domanda", "Rimuovi", "Bussola", "Fianco", "Scacchiera", "Nessun", "Scrivi", "Modifiche",
	"Tocca", "Mappa", "Decisione", "consigliata", "Diagramma", "Indice", "Annotazion", "Scegli",
	"novità", "rischio", "critico",
}

func TestWorkbenchCopyIsEnglish(t *testing.T) {
	html, err := os.ReadFile("workbench.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `<html lang="en">`) {
		t.Error(`workbench.html must declare <html lang="en">`)
	}
	files := []string{"workbench.html", "assets/workbench.js", "assets/workbench.css", "../review/critical.go", "../review/markdown.go", "../review/bench.go",
		"../diagram/svg.go", "../diagram/flow.go", "../diagram/sequence.go"}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range italianWords {
			re := regexp.MustCompile(`\b` + w)
			if loc := re.FindIndex(b); loc != nil {
				line := strings.Count(string(b[:loc[0]]), "\n") + 1
				t.Errorf("%s:%d contains Italian UI copy %q", f, line, w)
			}
		}
	}
	js, err := os.ReadFile("assets/workbench.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []string{"localStorage", "sessionStorage", "document.cookie", "indexedDB", "caches."} {
		if strings.Contains(string(js), api) {
			t.Errorf("workbench.js must not use %s: each run is a new origin and the workbench keeps no browser state", api)
		}
	}
}

func TestStylesKeepMinimumTextSize(t *testing.T) {
	css := readCSS(t)
	sizes := regexp.MustCompile(`font(?:-size)?:\s*(?:\d+\s+)?([0-9.]+)px`)
	for _, m := range sizes.FindAllStringSubmatchIndex(css, -1) {
		v, _ := strconv.ParseFloat(css[m[2]:m[3]], 64)
		if v < 12 {
			line := strings.Count(css[:m[0]], "\n") + 1
			t.Errorf("workbench.css:%d sets %s; UI text must be at least 12px", line, fmt.Sprint(v)+"px")
		}
	}
}
