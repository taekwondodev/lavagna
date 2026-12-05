package diagram

import (
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"testing"

	"github.com/taekwondodev/lavagna/internal/page"
)

func testFont(t testing.TB) *Font {
	t.Helper()
	b, err := fs.ReadFile(page.Assets, page.Font)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ParseFont(b)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestWidthMatchesChrome(t *testing.T) {
	f := testFont(t)
	b, err := os.ReadFile("testdata/chrome-widths.json")
	if err != nil {
		t.Fatal(err)
	}
	var chrome struct {
		Rows []struct {
			Label               string
			Size, Weight, Width float64
		}
	}
	if err := json.Unmarshal(b, &chrome); err != nil {
		t.Fatal(err)
	}
	covered := 0
	for _, row := range chrome.Rows {
		missing := false
		for _, r := range row.Label {
			if _, ok := f.cmap[r]; !ok {
				missing = true
			}
		}
		if missing {
			continue
		}
		covered++
		if got := f.Width(row.Label, row.Size, row.Weight); math.Abs(got-row.Width) > 0.016 {
			t.Errorf("%q at %v px, weight %v: %.4f, Chrome %.4f", row.Label, row.Size, row.Weight, got, row.Width)
		}
	}

	if covered != 240 {
		t.Errorf("compared %d covered rows, want 240", covered)
	}
}

func TestMissingGlyphIsOnePointOneEm(t *testing.T) {
	f := testFont(t)
	if got := f.Width("→", 12, 400); math.Abs(got-13.2) > 1e-9 {
		t.Errorf("→ at 12 px: %v, want 13.2", got)
	}

	if got, want := f.Width("Va→Te", 13, 650), f.Width("Va", 13, 650)+14.3+f.Width("Te", 13, 650); math.Abs(got-want) > 1e-9 {
		t.Errorf("Va→Te: %v, want %v", got, want)
	}
}

func TestNormalizeGuardsStaticAndBoundaryAxes(t *testing.T) {
	static := &Font{axis: [3]float64{0, 0, 0}}
	if v := static.normalize(400); math.IsNaN(v) || v != 0 {
		t.Fatalf("static normalize(400) = %v, want 0", v)
	}
	bound := &Font{axis: [3]float64{400, 400, 900}, avar: [][2]float64{{0, 0}, {0, 0}, {1, 1}}}
	for _, w := range []float64{100, 400, 700, 1000} {
		if v := bound.normalize(w); math.IsNaN(v) {
			t.Fatalf("boundary normalize(%v) = NaN", w)
		}
	}
}
