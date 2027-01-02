package review

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	docExts    = map[string]bool{".md": true, ".markdown": true, ".mdx": true, ".txt": true}
	visualExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".svg": true, ".html": true, ".htm": true}
	benchExts  = map[string]bool{".json": true, ".jsonl": true, ".ndjson": true, ".csv": true, ".tsv": true}
)

// Load inspects the CLI Request, reads local artifacts from disk/git, and prepares a Bundle.
func Load(req Request) (*Bundle, error) {
	cwd := req.Cwd
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return nil, err
		}
	}

	var (
		docTargets    []string
		visualTargets []string
		benchTargets  []string
		base          = req.Base
		wantDiff      = req.ForceDiff
		gitInfo       GitInfo
		gitChecked    bool
	)
	getGit := func() GitInfo {
		if !gitChecked {
			gitInfo = DiscoverGit(cwd)
			gitChecked = true
		}
		return gitInfo
	}

	for _, t := range req.Targets {
		if t == "-" {
			if req.Mode == ModeBench {
				benchTargets = append(benchTargets, "-")
			} else {
				docTargets = append(docTargets, "-")
			}
			continue
		}
		abs := t
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, t)
		}
		info, err := os.Stat(abs)
		if err != nil {
			// If it looks like a git range or ref (and --base wasn't set), accept it as diff base.
			if base == "" && !strings.HasPrefix(t, "-") && (strings.Contains(t, "..") || req.Mode == ModeAuto) {
				if git := getGit(); git.Root != "" {
					if strings.Contains(t, "..") {
						base = t
						wantDiff = true
						continue
					}
					if _, rerr := gitOut(git.Root, "rev-parse", "--verify", "--end-of-options", t); rerr == nil {
						base = t
						wantDiff = true
						continue
					}
				}
			}
			return nil, fmt.Errorf("target %q: %w", t, err)
		}
		if info.IsDir() {
			if req.Mode == ModeBench {
				files, err := listBenchDir(abs)
				if err != nil {
					return nil, err
				}
				benchTargets = append(benchTargets, files...)
				continue
			}
			visualTargets = append(visualTargets, abs)
			continue
		}
		ext := strings.ToLower(filepath.Ext(abs))
		switch {
		case req.Mode == ModeBench || (req.Mode == ModeAuto && benchExts[ext]):
			benchTargets = append(benchTargets, abs)
		case req.Mode == ModeView || visualExts[ext]:
			visualTargets = append(visualTargets, abs)
		case req.Mode == ModeSpec || docExts[ext]:
			docTargets = append(docTargets, abs)
		default:
			return nil, fmt.Errorf("unsupported file type %q (supported: .md, .json, .jsonl, .csv, .tsv, images, .svg, .html, or directory)", t)
		}
	}

	// Apply defaults when no explicit targets were given.
	if len(docTargets) == 0 && len(visualTargets) == 0 && len(benchTargets) == 0 && !wantDiff {
		switch req.Mode {
		case ModeSpec:
			if req.StdinPiped && req.Stdin != nil {
				docTargets = append(docTargets, "-")
			} else {
				return nil, errors.New("lavagna spec requires a Markdown file path or piped stdin (e.g. lavagna spec docs/spec.md)")
			}
		case ModeView:
			return nil, errors.New("lavagna view requires one or more image, SVG, HTML, or directory paths")
		case ModeBench:
			if req.StdinPiped && req.Stdin != nil {
				benchTargets = append(benchTargets, "-")
			} else {
				return nil, errors.New("lavagna bench requires a benchmark file (.json, .jsonl, .csv, .tsv, or go test -bench output) or piped stdin")
			}
		default:
			wantDiff = true
		}
	}

	acs, findings, err := LoadFindings(req.FindingsPath, req.ACs)
	if err != nil {
		return nil, err
	}

	bundle := &Bundle{
		Frames: map[string]*FrameBundle{},
		Assets: map[string]VisualAsset{},
	}

	git := getGit()
	if wantDiff {
		diff, err := loadDiff(git, base)
		if err != nil {
			return nil, err
		}
		AttachFindingCounts(diff, findings)
		bundle.Payload.Diff = diff
		bundle.Payload.Range = diff.Range
	}

	if git.Root != "" {
		bundle.Payload.Repo = filepath.Base(git.Root)
		bundle.Payload.Branch = git.Branch
	}

	if len(docTargets) > 0 {
		docs, err := loadDocs(cwd, git.Root, docTargets, req.Stdin)
		if err != nil {
			return nil, err
		}
		bundle.Payload.Docs = docs
	}

	if len(visualTargets) > 0 {
		visuals, frames, assets, err := loadVisuals(cwd, visualTargets)
		if err != nil {
			return nil, err
		}
		bundle.Payload.Visuals = visuals
		bundle.Frames = frames
		bundle.Assets = assets
	}

	if len(benchTargets) > 0 {
		bench, err := loadBench(benchTargets, req.Stdin)
		if err != nil {
			return nil, err
		}
		bundle.Payload.Bench = bench
	}

	if bundle.Payload.Diff != nil {
		AnnotateCriticalPaths(git.Root, bundle.Payload.Diff.Files)
	}
	bundle.Payload.ACs = acs
	bundle.Payload.Findings = findings
	bundle.Payload.TitleExplicit = strings.TrimSpace(req.Title) != ""
	bundle.Payload.Title = buildTitle(req.Title, bundle.Payload)

	return bundle, nil
}

func buildTitle(explicit string, p Payload) string {
	if t := strings.TrimSpace(explicit); t != "" {
		return t
	}
	var parts []string
	if p.Diff != nil {
		if p.Repo != "" {
			parts = append(parts, p.Repo)
		} else {
			parts = append(parts, "Diff")
		}
	}
	if len(p.Docs) == 1 {
		parts = append(parts, p.Docs[0].Title)
	} else if len(p.Docs) > 1 {
		parts = append(parts, fmt.Sprintf("%d documents", len(p.Docs)))
	}
	if len(p.Visuals) == 1 {
		parts = append(parts, p.Visuals[0].Name)
	} else if len(p.Visuals) > 1 {
		parts = append(parts, fmt.Sprintf("%d visuals", len(p.Visuals)))
	}
	if p.Bench != nil {
		if t := strings.TrimSpace(p.Bench.Title); t != "" {
			parts = append(parts, t)
		} else {
			parts = append(parts, "Benchmarks")
		}
	}
	if len(parts) == 0 {
		return "Lavagna Review"
	}
	return strings.Join(parts, " · ")
}

func readStdinBounded(r io.Reader) ([]byte, error) {
	if r == nil {
		return nil, errors.New("no stdin available")
	}
	b, err := io.ReadAll(io.LimitReader(r, MaxDocBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxDocBytes {
		return nil, fmt.Errorf("stdin exceeds %d bytes", MaxDocBytes)
	}
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, errors.New("stdin is empty")
	}
	return b, nil
}
