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
		base          = req.Base
		wantDiff      = req.ForceDiff
	)

	for _, t := range req.Targets {
		if t == "-" {
			docTargets = append(docTargets, "-")
			continue
		}
		abs := t
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(cwd, t)
		}
		info, err := os.Stat(abs)
		if err != nil {
			// If it looks like a git range or ref (and --base wasn't set), accept it as diff base.
			if base == "" && (strings.Contains(t, "..") || req.Mode == ModeAuto) {
				if git := DiscoverGit(cwd); git.Root != "" {
					if strings.Contains(t, "..") {
						base = t
						wantDiff = true
						continue
					}
					if _, rerr := gitOut(git.Root, "rev-parse", "--verify", t); rerr == nil {
						base = t
						wantDiff = true
						continue
					}
				}
			}
			return nil, fmt.Errorf("target %q: %w", t, err)
		}
		if info.IsDir() {
			visualTargets = append(visualTargets, abs)
			continue
		}
		ext := strings.ToLower(filepath.Ext(abs))
		switch {
		case req.Mode == ModeView || visualExts[ext]:
			visualTargets = append(visualTargets, abs)
		case req.Mode == ModeSpec || docExts[ext]:
			docTargets = append(docTargets, abs)
		default:
			return nil, fmt.Errorf("unsupported file type %q (supported: .md, images, .svg, .html, or directory)", t)
		}
	}

	// Apply defaults when no explicit targets were given.
	if len(docTargets) == 0 && len(visualTargets) == 0 && !wantDiff {
		switch req.Mode {
		case ModeSpec:
			if req.StdinPiped && req.Stdin != nil {
				docTargets = append(docTargets, "-")
			} else {
				return nil, errors.New("lavagna spec requires a Markdown file path or piped stdin (e.g. lavagna spec docs/spec.md)")
			}
		case ModeView:
			return nil, errors.New("lavagna view requires one or more image, SVG, HTML, or directory paths")
		default:
			if req.StdinPiped && req.Stdin != nil && base == "" {
				docTargets = append(docTargets, "-")
			} else {
				wantDiff = true
			}
		}
	}

	acs, findings, fileGoal, err := LoadFindings(req.FindingsPath, req.ACs)
	if err != nil {
		return nil, err
	}
	goal := strings.TrimSpace(req.Goal)
	if goal == "" {
		goal = fileGoal
	}

	bundle := &Bundle{
		Frames: map[string]*FrameBundle{},
		Assets: map[string]VisualAsset{},
	}

	gitInfo := DiscoverGit(cwd)
	if wantDiff {
		diff, ginfo, err := LoadDiff(cwd, base)
		if err != nil {
			return nil, err
		}
		gitInfo = ginfo
		AttachFindingCounts(diff, findings)
		bundle.Payload.Diff = diff
		bundle.Payload.Range = diff.Range
	}

	if gitInfo.Root != "" {
		bundle.Payload.Repo = filepath.Base(gitInfo.Root)
		bundle.Payload.Branch = gitInfo.Branch
	}

	var relDocPaths []string
	if len(docTargets) > 0 {
		docs, err := loadDocs(cwd, gitInfo.Root, docTargets, req.Stdin)
		if err != nil {
			return nil, err
		}
		bundle.Payload.Docs = docs
		for _, d := range docs {
			relDocPaths = append(relDocPaths, d.Path)
		}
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

	var diffFiles []DiffFile
	if bundle.Payload.Diff != nil {
		diffFiles = bundle.Payload.Diff.Files
	}
	bundle.Payload.Compass = BuildCompass(gitInfo.Root, goal, diffFiles, relDocPaths)
	// Sync updated Critical/RiskTags back onto Payload.Diff.Files (slice shares backing array).
	bundle.Payload.ACs = acs
	bundle.Payload.Findings = findings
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
		parts = append(parts, fmt.Sprintf("%d documenti", len(p.Docs)))
	}
	if len(p.Visuals) == 1 {
		parts = append(parts, p.Visuals[0].Name)
	} else if len(p.Visuals) > 1 {
		parts = append(parts, fmt.Sprintf("%d visual", len(p.Visuals)))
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
