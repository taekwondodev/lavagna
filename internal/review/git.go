package review

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/taekwondodev/lavagna/internal/highlight"
)

// GitInfo holds discovered Git repository metadata.
type GitInfo struct {
	Root   string
	Branch string
}

// DiscoverGit returns the Git top-level directory and current branch if cwd is inside a repo.
func DiscoverGit(cwd string) GitInfo {
	root, err := gitOut(cwd, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		return GitInfo{}
	}
	branch, _ := gitOut(root, "rev-parse", "--abbrev-ref", "HEAD")
	return GitInfo{Root: root, Branch: branch}
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func gitBytes(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(msg)
	}
	return out.Bytes(), nil
}

// LoadDiff reads and parses the git diff for cwd, choosing a sensible range when base is empty.
func LoadDiff(cwd, base string) (*DiffView, GitInfo, error) {
	info := DiscoverGit(cwd)
	diff, err := loadDiff(info, base)
	return diff, info, err
}

func loadDiff(info GitInfo, base string) (*DiffView, error) {
	if info.Root == "" {
		return nil, errors.New("not inside a git repository; pass a file path or run inside a git repo")
	}

	var (
		raw             []byte
		rangeLabel      string
		includeNew      bool
		untracked       []string
		untrackedLoaded bool
		err             error
	)

	diffFlags := []string{"diff", "--unified=3", "--find-renames", "--no-color", "--no-ext-diff"}

	if base != "" {
		if strings.HasPrefix(base, "-") {
			return nil, fmt.Errorf("invalid git ref %q: refs cannot start with '-'", base)
		}
		rangeLabel = base
		if strings.Contains(base, "..") {
			raw, err = gitBytes(info.Root, append(diffFlags, "--end-of-options", base, "--")...)
		} else {
			raw, err = gitBytes(info.Root, append(diffFlags, "--end-of-options", base, "--")...)
			includeNew = true
		}
		if err != nil {
			return nil, fmt.Errorf("git diff %s: %w", base, err)
		}
	} else {
		_, errHead := gitOut(info.Root, "rev-parse", "--verify", "HEAD")
		hasHead := errHead == nil
		if hasHead {
			raw, err = gitBytes(info.Root, append(diffFlags, "HEAD")...)
			if err != nil {
				return nil, fmt.Errorf("git diff HEAD: %w", err)
			}
			rangeLabel = "working tree"
			includeNew = true
		} else {
			raw, err = gitBytes(info.Root, append(diffFlags, "--cached")...)
			if err != nil {
				return nil, fmt.Errorf("git diff --cached: %w", err)
			}
			rangeLabel = "staged"
			includeNew = true
		}

		// Check untracked files once and reuse the list if includeNew stays true.
		untracked = listUntracked(info.Root)
		untrackedLoaded = true
		if len(raw) == 0 && len(untracked) == 0 && hasHead {
			if autoRange, ok := detectBranchDiffRange(info.Root, info.Branch); ok {
				raw, err = gitBytes(info.Root, append(diffFlags, autoRange)...)
				if err == nil && len(raw) > 0 {
					rangeLabel = autoRange
					includeNew = false
				}
			}
		}
		if len(raw) == 0 && len(untracked) == 0 && hasHead {
			if _, perr := gitOut(info.Root, "rev-parse", "--verify", "HEAD~1"); perr == nil {
				raw, err = gitBytes(info.Root, append(diffFlags, "HEAD~1..HEAD")...)
				if err == nil && len(raw) > 0 {
					rangeLabel = "HEAD~1..HEAD"
					includeNew = false
				}
			}
		}
	}

	truncated := false
	if len(raw) > MaxDiffBytes {
		cut := MaxDiffBytes
		for cut > 0 && !utf8.RuneStart(raw[cut]) {
			cut--
		}
		raw = raw[:cut]
		truncated = true
	}

	files := ParseUnifiedDiff(string(raw))
	if includeNew {
		if !untrackedLoaded {
			untracked = listUntracked(info.Root)
		}
		files = append(files, loadUntrackedFiles(info.Root, files, untracked)...)
	}

	return &DiffView{
		Range:     rangeLabel,
		Files:     files,
		Truncated: truncated,
	}, nil
}

func detectBranchDiffRange(root, branch string) (string, bool) {
	if branch == "" || branch == "HEAD" || branch == "main" || branch == "master" {
		return "", false
	}
	for _, candidate := range []string{"origin/main", "main", "origin/master", "master"} {
		if _, err := gitOut(root, "rev-parse", "--verify", candidate); err == nil {
			mb, err := gitOut(root, "merge-base", candidate, "HEAD")
			if err == nil && mb != "" {
				return candidate + "...HEAD", true
			}
		}
	}
	return "", false
}

func listUntracked(root string) []string {
	out, err := gitOut(root, "ls-files", "--others", "--exclude-standard")
	if err != nil || out == "" {
		return nil
	}
	var list []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			list = append(list, line)
		}
	}
	return list
}

func loadUntrackedFiles(root string, existing []DiffFile, untracked []string) []DiffFile {
	if len(untracked) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(existing))
	for _, f := range existing {
		seen[f.Path] = true
	}
	var added []DiffFile
	for _, rel := range untracked {
		if seen[rel] || len(added) >= MaxUntracked {
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		df := DiffFile{Path: rel, Status: "A"}
		if info.Size() > MaxFileBytes {
			df.Truncated = true
			added = append(added, df)
			continue
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			continue
		}
		if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
			df.Binary = true
			added = append(added, df)
			continue
		}
		text := strings.TrimSuffix(string(b), "\n")
		if text == "" {
			added = append(added, df)
			continue
		}
		rawLines := strings.Split(text, "\n")
		hlLines := highlight.Lines(rel, text)
		hunk := DiffHunk{
			Header:   fmt.Sprintf("@@ -0,0 +1,%d @@ (new file)", len(rawLines)),
			OldStart: 0,
			NewStart: 1,
			Lines:    make([]DiffLine, 0, len(rawLines)),
		}
		for i, rawLine := range rawLines {
			hl := ""
			if i < len(hlLines) {
				hl = hlLines[i]
			}
			hunk.Lines = append(hunk.Lines, DiffLine{
				Kind:    "add",
				NewLine: i + 1,
				HTML:    hl,
				Text:    rawLine,
			})
		}
		df.Adds = len(rawLines)
		df.Hunks = []DiffHunk{hunk}
		added = append(added, df)
	}
	return added
}

// ParseUnifiedDiff parses `git diff --unified=N` output into structured DiffFiles with syntax highlighting.
func ParseUnifiedDiff(raw string) []DiffFile {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	lines := strings.Split(raw, "\n")
	var files []DiffFile
	var cur *DiffFile
	var curHunk *DiffHunk
	oldLine, newLine := 0, 0

	flushHunk := func() {
		if cur != nil && curHunk != nil {
			highlightHunk(cur.Path, curHunk)
			cur.Hunks = append(cur.Hunks, *curHunk)
			curHunk = nil
		}
	}
	flushFile := func() {
		flushHunk()
		if cur != nil {
			files = append(files, *cur)
			cur = nil
		}
	}

	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			flushFile()
			oldP, newP := parseDiffHeaderPaths(line)
			cur = &DiffFile{Path: newP, Status: "M"}
			if oldP != "" && oldP != newP {
				cur.OldPath = oldP
			}
			continue
		}
		if cur == nil {
			continue
		}
		if curHunk == nil {
			switch {
			case strings.HasPrefix(line, "new file mode "):
				cur.Status = "A"
			case strings.HasPrefix(line, "deleted file mode "):
				cur.Status = "D"
			case strings.HasPrefix(line, "rename from "):
				cur.Status = "R"
				cur.OldPath = strings.TrimPrefix(line, "rename from ")
			case strings.HasPrefix(line, "rename to "):
				cur.Status = "R"
				cur.Path = strings.TrimPrefix(line, "rename to ")
			case strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch":
				cur.Binary = true
			case strings.HasPrefix(line, "--- "):
				if p := cleanPatchPath(strings.TrimPrefix(line, "--- ")); p != "" && cur.OldPath == "" && p != cur.Path {
					cur.OldPath = p
				}
			case strings.HasPrefix(line, "+++ "):
				if p := cleanPatchPath(strings.TrimPrefix(line, "+++ ")); p != "" {
					cur.Path = p
				}
			case strings.HasPrefix(line, "@@ "):
				os, ns := parseHunkHeader(line)
				oldLine, newLine = os, ns
				curHunk = &DiffHunk{Header: line, OldStart: os, NewStart: ns}
			}
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			flushHunk()
			os, ns := parseHunkHeader(line)
			oldLine, newLine = os, ns
			curHunk = &DiffHunk{Header: line, OldStart: os, NewStart: ns}
			continue
		}
		if strings.HasPrefix(line, `\ No newline at end of file`) {
			continue
		}
		if len(line) == 0 {
			// Trailing newline at end of diff output
			continue
		}
		switch line[0] {
		case '+':
			curHunk.Lines = append(curHunk.Lines, DiffLine{
				Kind:    "add",
				NewLine: newLine,
				Text:    line[1:],
			})
			newLine++
			cur.Adds++
		case '-':
			curHunk.Lines = append(curHunk.Lines, DiffLine{
				Kind:    "del",
				OldLine: oldLine,
				Text:    line[1:],
			})
			oldLine++
			cur.Dels++
		case ' ':
			curHunk.Lines = append(curHunk.Lines, DiffLine{
				Kind:    "ctx",
				OldLine: oldLine,
				NewLine: newLine,
				Text:    line[1:],
			})
			oldLine++
			newLine++
		}
	}
	flushFile()
	return files
}

func highlightHunk(filePath string, hunk *DiffHunk) {
	if len(hunk.Lines) == 0 {
		return
	}
	// Highlight old-side stream (ctx + del) and new-side stream (ctx + add)
	// independently so multiline comments/strings remain accurate per side.
	var oldIdx, newIdx []int
	var oldText, newText strings.Builder
	for i, l := range hunk.Lines {
		if l.Kind == "ctx" || l.Kind == "del" {
			if len(oldIdx) > 0 {
				oldText.WriteByte('\n')
			}
			oldText.WriteString(l.Text)
			oldIdx = append(oldIdx, i)
		}
		if l.Kind == "ctx" || l.Kind == "add" {
			if len(newIdx) > 0 {
				newText.WriteByte('\n')
			}
			newText.WriteString(l.Text)
			newIdx = append(newIdx, i)
		}
	}
	if len(oldIdx) > 0 {
		hlOld := highlight.Lines(filePath, oldText.String())
		for k, idx := range oldIdx {
			if k < len(hlOld) {
				hunk.Lines[idx].HTML = hlOld[k]
			}
		}
	}
	if len(newIdx) > 0 {
		hlNew := highlight.Lines(filePath, newText.String())
		for k, idx := range newIdx {
			if k < len(hlNew) {
				hunk.Lines[idx].HTML = hlNew[k]
			}
		}
	}
}

func parseDiffHeaderPaths(line string) (string, string) {
	rest := strings.TrimPrefix(line, "diff --git ")
	// Handle standard "a/foo b/foo" and quoted paths cleanly.
	if strings.HasPrefix(rest, `"`) {
		parts := splitQuotedPair(rest)
		if len(parts) == 2 {
			return cleanPatchPath(parts[0]), cleanPatchPath(parts[1])
		}
	}
	if idx := strings.Index(rest, " b/"); idx > 0 {
		return cleanPatchPath(rest[:idx]), cleanPatchPath(rest[idx+1:])
	}
	fields := strings.Fields(rest)
	if len(fields) >= 2 {
		return cleanPatchPath(fields[0]), cleanPatchPath(fields[len(fields)-1])
	}
	return "", rest
}

func splitQuotedPair(s string) []string {
	var out []string
	for len(s) > 0 {
		s = strings.TrimLeft(s, " ")
		if s == "" {
			break
		}
		if s[0] == '"' {
			end := 1
			for end < len(s) {
				if s[end] == '\\' && end+1 < len(s) {
					end += 2
					continue
				}
				if s[end] == '"' {
					break
				}
				end++
			}
			if end < len(s) {
				unq, err := strconv.Unquote(s[:end+1])
				if err == nil {
					out = append(out, unq)
				} else {
					out = append(out, s[1:end])
				}
				s = s[end+1:]
				continue
			}
		}
		sp := strings.IndexByte(s, ' ')
		if sp < 0 {
			out = append(out, s)
			break
		}
		out = append(out, s[:sp])
		s = s[sp+1:]
	}
	return out
}

func cleanPatchPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "/dev/null" {
		return ""
	}
	if strings.HasPrefix(p, `"`) && strings.HasSuffix(p, `"`) {
		if unq, err := strconv.Unquote(p); err == nil {
			p = unq
		}
	}
	if strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/") {
		return p[2:]
	}
	return p
}

func parseHunkHeader(line string) (int, int) {
	// @@ -12,7 +14,9 @@ optional context
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end > 0 {
		rest = rest[:end]
	}
	parts := strings.Fields(rest)
	var oldStart, newStart int
	for _, p := range parts {
		if strings.HasPrefix(p, "-") {
			oldStart = parseStartNum(p[1:])
		} else if strings.HasPrefix(p, "+") {
			newStart = parseStartNum(p[1:])
		}
	}
	return oldStart, newStart
}

func parseStartNum(s string) int {
	if comma := strings.IndexByte(s, ','); comma >= 0 {
		s = s[:comma]
	}
	n, _ := strconv.Atoi(s)
	return n
}
