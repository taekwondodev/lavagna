package review

import "io"

const (
	MaxDiffBytes    = 8 << 20
	MaxFileBytes    = 512 << 10
	MaxUntracked    = 40
	MaxDocBytes     = 2 << 20
	MaxFindingsByte = 2 << 20
)

// Mode selects the default behavior when no explicit targets are given.
type Mode string

const (
	ModeAuto Mode = "review"
	ModeSpec Mode = "spec"
	ModeView Mode = "view"
)

// Request captures CLI inputs for one review invocation.
type Request struct {
	Mode         Mode
	Targets      []string
	Base         string
	ForceDiff    bool
	Goal         string
	ACs          []string
	FindingsPath string
	Title        string
	Cwd          string
	Stdin        io.Reader
	StdinPiped   bool
}

// Bundle is the prepared artifact package served by the one-shot HTTP server.
type Bundle struct {
	Payload  Payload
	Frames   map[string]*FrameBundle
	Assets   map[string]VisualAsset
	Cleanup  func()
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
	Title    string       `json:"title"`
	Repo     string       `json:"repo,omitempty"`
	Branch   string       `json:"branch,omitempty"`
	Range    string       `json:"range,omitempty"`
	Compass  Compass      `json:"compass"`
	ACs      []ACItem     `json:"acs,omitempty"`
	Findings []Finding    `json:"findings,omitempty"`
	Diff     *DiffView    `json:"diff,omitempty"`
	Docs     []DocView    `json:"docs,omitempty"`
	Visuals  []VisualItem `json:"visuals,omitempty"`
}

// Compass powers the Direction & Critical-Path Guard bar.
type Compass struct {
	Direction     string        `json:"direction,omitempty"`
	Goal          string        `json:"goal,omitempty"`
	Source        string        `json:"source,omitempty"`
	ConfigPresent bool          `json:"configPresent,omitempty"`
	Invariants    []string      `json:"invariants,omitempty"`
	Avoid         []string      `json:"avoid,omitempty"`
	CriticalPaths []string      `json:"criticalPaths,omitempty"`
	CompassDocs   []CompassDoc  `json:"compassDocs,omitempty"`
	Signals       []string      `json:"signals,omitempty"`
	BlastRadius   []ModuleChurn `json:"blastRadius,omitempty"`
	CriticalFiles int           `json:"criticalFiles"`
	TotalFiles    int           `json:"totalFiles"`
	TotalAdds     int           `json:"totalAdds"`
	TotalDels     int           `json:"totalDels"`
	Scope         string        `json:"scope"` // "focused", "wide", "critical"
}

type CompassDoc struct {
	Path    string `json:"path"`
	Summary string `json:"summary,omitempty"`
}

type ModuleChurn struct {
	Area          string `json:"area"`
	Files         int    `json:"files"`
	Adds          int    `json:"adds"`
	Dels          int    `json:"dels"`
	CriticalCount int    `json:"criticalCount,omitempty"`
}

// ProjectConfig is the optional repo-root .lavagna.json schema.
type ProjectConfig struct {
	Direction     string   `json:"direction,omitempty"`
	Invariants    []string `json:"invariants,omitempty"`
	CriticalPaths []string `json:"critical_paths,omitempty"`
	Avoid         []string `json:"avoid,omitempty"`
}

type ACItem struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Status string `json:"status,omitempty"` // optional initial status from findings JSON
}

type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // hard, spec, act_on, consider, smell, rule-proposal, info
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
	Path          string     `json:"path"`
	OldPath       string     `json:"oldPath,omitempty"`
	Status        string     `json:"status"` // M, A, D, R
	Adds          int        `json:"adds"`
	Dels          int        `json:"dels"`
	Binary        bool       `json:"binary,omitempty"`
	Truncated     bool       `json:"truncated,omitempty"`
	Critical      bool       `json:"critical,omitempty"`
	RiskTags      []string   `json:"riskTags,omitempty"`
	FindingCount  int        `json:"findingCount,omitempty"`
	Hunks         []DiffHunk `json:"hunks,omitempty"`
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
	Text    string `json:"text,omitempty"`
}

// DocView represents one Markdown spec/ADR/doc (populated in Slice 2).
type DocView struct {
	ID        string       `json:"id"`
	Path      string       `json:"path"`
	Title     string       `json:"title"`
	HTML      string       `json:"html"`
	TOC       []TOCEntry   `json:"toc,omitempty"`
	Decisions []DocChoice  `json:"decisions,omitempty"`
	Lines     int          `json:"lines"`
	Critical  bool         `json:"critical,omitempty"`
}

type TOCEntry struct {
	ID    string `json:"id"`
	Level int    `json:"level"`
	Text  string `json:"text"`
	Line  int    `json:"line"`
}

type DocChoice struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Line    int              `json:"line"`
	Options []DocChoiceOption `json:"options"`
}

type DocChoiceOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Detail      string `json:"detail,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// VisualItem represents one image, SVG, or HTML bundle (populated in Slice 3).
type VisualItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"` // image, svg, html
	URL      string `json:"url"`
	FrameURL string `json:"frameUrl,omitempty"`
	Group    string `json:"group,omitempty"`
}

// Result is the ultra-compact JSON emitted to stdout on submit.
type Result struct {
	Lavagna   string                     `json:"lavagna"`
	Verdict   string                     `json:"verdict,omitempty"`
	Direction string                     `json:"direction,omitempty"`
	Note      string                     `json:"note,omitempty"`
	Diff      []DiffComment              `json:"diff,omitempty"`
	Doc       []DocComment               `json:"doc,omitempty"`
	Choices   map[string]string          `json:"choices,omitempty"`
	Visual    []VisualPin                `json:"visual,omitempty"`
	Pick      string                     `json:"pick,omitempty"`
	Findings  map[string]FindingDecision `json:"findings,omitempty"`
	ACs       map[string]string          `json:"acs,omitempty"`
}

type DiffComment struct {
	Path    string `json:"path"`
	Side    string `json:"side,omitempty"` // new, old
	Lines   string `json:"lines"`
	Tag     string `json:"tag,omitempty"` // fix, drift, critical-path, question, remove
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
