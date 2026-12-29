package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"

	"github.com/taekwondodev/lavagna/internal/review"
)

var (
	mdLinkRE    = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	mdHeadingRE = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
)

func checkMarkdownLinks(root string, files []string) []string {
	var errs []string
	anchorCache := map[string]map[string]bool{}

	anchorsFor := func(path string) map[string]bool {
		if m, ok := anchorCache[path]; ok {
			return m
		}
		m := map[string]bool{}
		b, err := os.ReadFile(path)
		if err == nil {
			seen := map[string]int{}
			inFence := false
			for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
					inFence = !inFence
					continue
				}
				if inFence {
					continue
				}
				if hm := mdHeadingRE.FindStringSubmatch(line); hm != nil {
					slug := githubSlug(strings.TrimRight(hm[1], "# \t"))
					if n := seen[slug]; n > 0 {
						seen[slug] = n + 1
						m[slug+"-"+itoaSimple(n)] = true
					} else {
						seen[slug] = 1
						m[slug] = true
					}
				}
			}
		}
		anchorCache[path] = m
		return m
	}

	for _, rel := range files {
		abs := filepath.Join(root, rel)
		b, err := os.ReadFile(abs)
		if err != nil {
			errs = append(errs, rel+": "+err.Error())
			continue
		}
		inFence := false
		for idx, rawLine := range strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n") {
			t := strings.TrimSpace(rawLine)
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			stripped := stripInlineCode(rawLine)
			for _, match := range mdLinkRE.FindAllStringSubmatch(stripped, -1) {
				target := strings.TrimSpace(match[1])
				if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
					continue
				}
				filePart, anchor, hasAnchor := strings.Cut(target, "#")
				resolved := abs
				if filePart != "" {
					if strings.HasPrefix(filePart, "/") {
						resolved = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(filePart, "/")))
					} else {
						resolved = filepath.Join(filepath.Dir(abs), filepath.FromSlash(filePart))
					}
					if _, err := os.Stat(resolved); err != nil {
						errs = append(errs, rel+":"+itoaSimple(idx+1)+": broken link "+target)
						continue
					}
				}
				if hasAnchor && anchor != "" && strings.HasSuffix(strings.ToLower(resolved), ".md") {
					if !anchorsFor(resolved)[strings.ToLower(anchor)] {
						errs = append(errs, rel+":"+itoaSimple(idx+1)+": broken anchor "+target)
					}
				}
			}
		}
	}
	return errs
}

func stripInlineCode(line string) string {
	var b strings.Builder
	inCode := false
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			inCode = !inCode
			continue
		}
		if !inCode {
			b.WriteByte(line[i])
		}
	}
	return b.String()
}

func githubSlug(heading string) string {
	// Strip basic inline formatting markers
	heading = strings.NewReplacer("`", "", "*", "", "_", "").Replace(heading)
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		case r == ' ' || r == '-':
			b.WriteByte('-')
		}
	}
	return b.String()
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestRepoMarkdownLinksAndAnchors(t *testing.T) {
	var docs []string
	for _, top := range []string{"AGENTS.md", "README.md", "CONTEXT.md", "SECURITY.md"} {
		if _, err := os.Stat(top); err == nil {
			docs = append(docs, top)
		}
	}
	for _, dir := range []string{"docs", "skills"} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				docs = append(docs, p)
			}
			return nil
		})
	}
	if len(docs) == 0 {
		t.Fatal("no markdown docs discovered")
	}
	if errs := checkMarkdownLinks(".", docs); len(errs) > 0 {
		t.Fatalf("broken markdown links/anchors:\n%s", strings.Join(errs, "\n"))
	}
}

func TestCheckMarkdownLinksCatchesBrokenTargetsAndAnchors(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "target.md"), []byte("# Valid Heading\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "doc.md"), []byte(strings.Join([]string{
		"[ok](target.md#valid-heading)",
		"[missing file](nope.md)",
		"[missing anchor](target.md#does-not-exist)",
		"`[ignored](missing.md)`",
	}, "\n")), 0o644)

	errs := checkMarkdownLinks(dir, []string{"doc.md"})
	if len(errs) != 2 {
		t.Fatalf("expected 2 errors (missing file + missing anchor), got %d:\n%s", len(errs), strings.Join(errs, "\n"))
	}
}

func TestRepoReviewRulesCriticalPathsLoadAndFlag(t *testing.T) {
	files := []review.DiffFile{
		{Path: "main.go", Status: "M", Adds: 5},
		{Path: "internal/live/server.go", Status: "M", Adds: 10},
		{Path: "internal/live/server_test.go", Status: "M", Adds: 4},
		{Path: "README.md", Status: "M", Adds: 2},
	}
	review.AnnotateCriticalPaths(".", files)
	if !files[0].Critical || !files[1].Critical || files[2].Critical || files[3].Critical {
		t.Fatalf("unexpected critical-path classification for lavagna repo: %+v", files)
	}
	var sawRule bool
	for _, r := range files[1].Risks {
		if r.Tag == "critical-path" && r.Why == "internal/live/**" {
			sawRule = true
		}
	}
	if !sawRule {
		t.Fatalf("expected internal/live/server.go to match review-rules.json glob, got %+v", files[1].Risks)
	}
}
