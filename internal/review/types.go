package review

import "io"

const (
	MaxDiffBytes    = 8 << 20
	MaxFileBytes    = 512 << 10
	MaxUntracked    = 40
	MaxDocBytes     = 2 << 20
	MaxFindingsByte    = 2 << 20
	MaxBenchBytes      = 2 << 20
	MaxBenchFiles      = 32
	MaxBenchTotalBytes = 8 << 20
)

// Mode selects the default behavior when no explicit targets are given.
type Mode string

const (
	ModeAuto  Mode = "review"
	ModeSpec  Mode = "spec"
	ModeView  Mode = "view"
	ModeBench Mode = "bench"
)

// Request captures CLI inputs for one review invocation.
type Request struct {
	Mode         Mode
	Targets      []string
	Base         string
	ForceDiff    bool
	ACs          []string
	FindingsPath string
	Title        string
	Cwd          string
	Stdin        io.Reader
	StdinPiped   bool
}

// Bundle is the prepared artifact package served by the one-shot HTTP server.
type Bundle struct {
	Payload Payload
	Frames  map[string]*FrameBundle
	Assets  map[string]VisualAsset
	Cleanup func()
}

// FrameBundle holds a sandboxed HTML visual bundle's files.
type FrameBundle struct {
	Key   string
	Entry string
	Files map[string]VisualAsset
}

// VisualAsset holds one validated visual file's bytes and MIME type.
type VisualAsset struct {
	Path        string
	ContentType string
	Data        []byte
}

// Payload is serialized to /s/{cap}/data for the workbench UI.
type Payload struct {
	Title         string       `json:"title"`
	TitleExplicit bool         `json:"titleExplicit,omitempty"`
	Repo          string       `json:"repo,omitempty"`
	Branch        string       `json:"branch,omitempty"`
	Range         string       `json:"range,omitempty"`
	ACs           []ACItem     `json:"acs,omitempty"`
	Findings      []Finding    `json:"findings,omitempty"`
	Diff          *DiffView    `json:"diff,omitempty"`
	Docs          []DocView    `json:"docs,omitempty"`
	Visuals       []VisualItem `json:"visuals,omitempty"`
	Bench         *BenchView   `json:"bench,omitempty"`
}

// Risk says why a changed file sits on a critical path.
type Risk struct {
	Tag string `json:"tag"` // critical-path, dependency, security, persistence, contract
	Why string `json:"why"`
}

type ACItem struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Status string `json:"status,omitempty"` // optional initial status from findings JSON
}

type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // high, medium, low, info (or custom severity label)
	Category string `json:"category,omitempty"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`
	Title    string `json:"title"`
	Detail   string `json:"detail,omitempty"`
	Rule     string `json:"rule,omitempty"`
}

type DiffView struct {
	Range     string     `json:"range"`
	Files     []DiffFile `json:"files"`
	Truncated bool       `json:"truncated,omitempty"`
}

type DiffFile struct {
	Path         string     `json:"path"`
	OldPath      string     `json:"oldPath,omitempty"`
	Status       string     `json:"status"` // M, A, D, R
	Adds         int        `json:"adds"`
	Dels         int        `json:"dels"`
	Binary       bool       `json:"binary,omitempty"`
	Truncated    bool       `json:"truncated,omitempty"`
	Critical     bool       `json:"critical,omitempty"`
	Risks        []Risk     `json:"risks,omitempty"`
	FindingCount int        `json:"findingCount,omitempty"`
	Hunks        []DiffHunk `json:"hunks,omitempty"`
}

type DiffHunk struct {
	Header   string     `json:"header"`
	OldStart int        `json:"oldStart"`
	NewStart int        `json:"newStart"`
	Lines    []DiffLine `json:"lines"`
}

type DiffLine struct {
	Kind    string `json:"kind"` // ctx, add, del
	OldLine int    `json:"oldLine,omitempty"`
	NewLine int    `json:"newLine,omitempty"`
	HTML    string `json:"html"`
	Text    string `json:"-"`
}

// DocView represents one rendered Markdown spec, ADR, or document.
type DocView struct {
	ID        string      `json:"id"`
	Path      string      `json:"path"`
	Title     string      `json:"title"`
	HTML      string      `json:"html"`
	TOC       []TOCEntry  `json:"toc,omitempty"`
	Decisions []DocChoice `json:"decisions,omitempty"`
	Lines     int         `json:"lines"`
}

type TOCEntry struct {
	ID    string `json:"id"`
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

type DocChoice struct {
	ID      string            `json:"id"`
	Title   string            `json:"title"`
	Line    int               `json:"line"`
	Options []DocChoiceOption `json:"options"`
}

type DocChoiceOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// VisualItem represents one image, SVG, or sandboxed HTML bundle.
type VisualItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"` // image, svg, html
	URL      string `json:"url"`
	FrameURL string `json:"frameUrl,omitempty"`
	Group    string `json:"group,omitempty"`
}

// BenchView represents structured benchmark, eval, or ablation results.
type BenchView struct {
	Title    string        `json:"title,omitempty"`
	Summary  string        `json:"summary,omitempty"`
	Runs     []BenchRun    `json:"runs"`
	Baseline string        `json:"baseline,omitempty"`
	Compare  string        `json:"compare,omitempty"`
	Winner   string        `json:"winner,omitempty"`
	Metrics  []BenchMetric `json:"metrics"`
	Cases    []BenchCase   `json:"cases,omitempty"`
	Source   string        `json:"source,omitempty"` // "json", "csv", "jsonl", "go-bench"
}

type BenchRun struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
}

type BenchMetric struct {
	ID          string             `json:"id"`
	Label       string             `json:"label"`
	Unit        string             `json:"unit,omitempty"`
	Better      string             `json:"better,omitempty"` // "higher", "lower", or "" (neutral)
	Target      *float64           `json:"target,omitempty"`
	TargetLabel string             `json:"targetLabel,omitempty"`
	Values      map[string]float64 `json:"values"`
}

type BenchCase struct {
	ID     string            `json:"id"`
	Label  string            `json:"label"`
	Status map[string]string `json:"status,omitempty"`
	Note   map[string]string `json:"note,omitempty"`
}

// Result is the ultra-compact JSON emitted to stdout on submit.
type Result struct {
	Lavagna  string                     `json:"lavagna"`
	Verdict  string                     `json:"verdict,omitempty"`
	Note     string                     `json:"note,omitempty"`
	Diff     []DiffComment              `json:"diff,omitempty"`
	Doc      []DocComment               `json:"doc,omitempty"`
	Choices  map[string]string          `json:"choices,omitempty"`
	Visual   []VisualPin                `json:"visual,omitempty"`
	Bench    []BenchComment             `json:"bench,omitempty"`
	Pick     string                     `json:"pick,omitempty"`
	Picks    map[string]string          `json:"picks,omitempty"`
	Findings map[string]FindingDecision `json:"findings,omitempty"`
	ACs      map[string]string          `json:"acs,omitempty"`
}

type BenchComment struct {
	Metric  string `json:"metric,omitempty"`
	Run     string `json:"run,omitempty"`
	Case    string `json:"case,omitempty"`
	Tag     string `json:"tag,omitempty"`
	Comment string `json:"comment"`
}

type DiffComment struct {
	Path    string `json:"path"`
	Side    string `json:"side,omitempty"` // new, old
	Lines   string `json:"lines"`
	Tag     string `json:"tag,omitempty"` // fix, drift, question, remove
	Comment string `json:"comment"`
}

type DocComment struct {
	File    string `json:"file"`
	Lines   string `json:"lines,omitempty"`
	Quote   string `json:"quote,omitempty"`
	Tag     string `json:"tag,omitempty"`
	Comment string `json:"comment"`
}

type VisualPin struct {
	Target   string  `json:"target"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w,omitempty"`
	H        float64 `json:"h,omitempty"`
	Selector string  `json:"selector,omitempty"`
	Tag      string  `json:"tag,omitempty"`
	Comment  string  `json:"comment"`
	Crop     string  `json:"crop,omitempty"`
}

type FindingDecision struct {
	Decision string `json:"decision"` // fix, waive, defer, dismiss
	Note     string `json:"note,omitempty"`
}
