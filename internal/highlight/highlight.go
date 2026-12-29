package highlight

import (
	"html"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

type lexicon struct {
	comments       []string
	blocks         [][2]string
	quotes         string
	raw            [][2]string
	keywords       map[string]bool
	literals       map[string]bool
	rawNoEscape    bool
	singleNoEscape bool
	yamlQuotes     bool
	caseFold       bool
	rustChars      bool
	special        [128]bool
}

var asciiWord [128]bool

func init() {
	for c := byte('a'); c <= 'z'; c++ {
		asciiWord[c] = true
	}
	for c := byte('A'); c <= 'Z'; c++ {
		asciiWord[c] = true
	}
	for c := byte('0'); c <= '9'; c++ {
		asciiWord[c] = true
	}
	asciiWord['_'] = true
	asciiWord['$'] = true

	for _, lx := range lexicons {
		for _, p := range lx.comments {
			if len(p) > 0 && p[0] < utf8.RuneSelf {
				lx.special[p[0]] = true
			}
		}
		for _, d := range lx.blocks {
			if len(d[0]) > 0 && d[0][0] < utf8.RuneSelf {
				lx.special[d[0][0]] = true
			}
		}
		for _, d := range lx.raw {
			if len(d[0]) > 0 && d[0][0] < utf8.RuneSelf {
				lx.special[d[0][0]] = true
			}
		}
		for i := 0; i < len(lx.quotes); i++ {
			if lx.quotes[i] < utf8.RuneSelf {
				lx.special[lx.quotes[i]] = true
			}
		}
		if lx.rustChars {
			lx.special['\''] = true
		}
		for c := byte('0'); c <= '9'; c++ {
			lx.special[c] = true
		}
	}
}

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	cBlock        = [][2]string{{"/*", "*/"}}
	cLiteral      = words("true false null")
	jsKeys        = "async await break case catch class const continue debugger default delete do else export extends finally for from function get if import in instanceof let new of return set static super switch this throw try typeof var void while with yield"
	jsLex         = &lexicon{comments: []string{"//"}, blocks: cBlock, quotes: `"'`, raw: [][2]string{{"`", "`"}}, keywords: words(jsKeys), literals: words("true false null undefined NaN Infinity")}
	tsLex         = &lexicon{comments: []string{"//"}, blocks: cBlock, quotes: `"'`, raw: [][2]string{{"`", "`"}}, keywords: words(jsKeys + " abstract any as asserts boolean declare enum implements infer interface is keyof namespace never number private protected public readonly satisfies string symbol type unknown"), literals: words("true false null undefined NaN Infinity")}
	cLex          = &lexicon{comments: []string{"//"}, blocks: cBlock, quotes: `"'`, keywords: words("auto break case char const continue default do double else enum extern float for goto if inline int long register restrict return short signed sizeof static struct switch typedef union unsigned void volatile while class namespace template typename public private protected virtual override new delete this using try catch throw nullptr constexpr bool"), literals: words("true false NULL nullptr")}
	sqlKeys       = "select from where and or not insert into values update set delete create table index view drop alter add primary key foreign references join left right inner outer on group by order having limit offset as distinct union all case when then else end begin commit rollback transaction exists in is like returning integer text varchar boolean"
	shLex         = &lexicon{comments: []string{"#"}, quotes: `"'`, keywords: words("if then else elif fi case esac for while until do done in function return local export readonly set unset shift exit break continue source alias and or not end begin switch"), literals: words("true false"), singleNoEscape: true}
	dockerfileLex = &lexicon{comments: []string{"#"}, quotes: `"'`, keywords: words("from run cmd label expose env add copy entrypoint volume user workdir arg onbuild stopsignal healthcheck shell"), caseFold: true}
	yamlLex       = &lexicon{comments: []string{"#"}, quotes: `"'`, literals: words("true false null yes no on off"), yamlQuotes: true}
	markupLex     = &lexicon{blocks: [][2]string{{"<!--", "-->"}}, quotes: `"`, keywords: words("doctype html head body div span main section article header footer nav button input form table thead tbody tr th td pre code script style link meta svg path rect circle text g"), caseFold: true}
)

var lexicons = map[string]*lexicon{
	".go":        {comments: []string{"//"}, blocks: cBlock, quotes: `"'`, raw: [][2]string{{"`", "`"}}, keywords: words("break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var any bool byte complex64 complex128 error float32 float64 int int8 int16 int32 int64 rune string uint uint8 uint16 uint32 uint64 uintptr"), literals: words("true false nil iota"), rawNoEscape: true},
	".js":        jsLex,
	".mjs":       jsLex,
	".cjs":       jsLex,
	".jsx":       jsLex,
	".ts":        tsLex,
	".mts":       tsLex,
	".cts":       tsLex,
	".tsx":       tsLex,
	".py":        {comments: []string{"#"}, quotes: `"'`, raw: [][2]string{{`"""`, `"""`}, {"'''", "'''"}}, keywords: words("and as assert async await break class continue def del elif else except finally for from global if import in is lambda match case nonlocal not or pass raise return try while with yield self"), literals: words("True False None")},
	".rs":        {comments: []string{"//"}, blocks: cBlock, quotes: `"`, keywords: words("as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait type unsafe use where while bool char str u8 u16 u32 u64 u128 usize i8 i16 i32 i64 i128 isize f32 f64 String Vec Option Result Box"), literals: words("true false None Some Ok Err"), rustChars: true},
	".java":      {comments: []string{"//"}, blocks: cBlock, quotes: `"'`, raw: [][2]string{{`"""`, `"""`}}, keywords: words("abstract assert boolean break byte case catch char class const continue default do double else enum extends final finally float for if implements import instanceof int interface long native new package private protected public record return short static super switch synchronized this throw throws try var void volatile while"), literals: cLiteral},
	".kt":        {comments: []string{"//"}, blocks: cBlock, quotes: `"'`, raw: [][2]string{{`"""`, `"""`}}, keywords: words("as break class continue data do else enum for fun if import in interface is object override package private protected public return sealed super this throw try typealias val var when while suspend"), literals: cLiteral},
	".swift":     {comments: []string{"//"}, blocks: cBlock, quotes: `"`, raw: [][2]string{{`"""`, `"""`}}, keywords: words("actor as async await break case catch class continue default defer do else enum extension fileprivate for func guard if import in init inout internal is let private protocol public return self Self static struct switch throw throws try var where while"), literals: words("true false nil")},
	".c":         cLex,
	".h":         cLex,
	".cc":        cLex,
	".cpp":       cLex,
	".cxx":       cLex,
	".hpp":       cLex,
	".cs":        {comments: []string{"//"}, blocks: cBlock, quotes: `"'`, keywords: words("abstract as async await base bool break byte case catch char class const continue decimal default delegate do double else enum event explicit extern finally fixed float for foreach if implicit in int interface internal is lock long namespace new object operator out override params private protected public readonly record ref return sealed short static string struct switch this throw try typeof uint ulong using var virtual void volatile while"), literals: cLiteral},
	".rb":        {comments: []string{"#"}, quotes: `"'`, keywords: words("alias and begin break case class def do else elsif end ensure for if in module next not or redo rescue retry return self super then unless until when while yield require attr_reader attr_accessor"), literals: words("true false nil")},
	".php":       {comments: []string{"//", "#"}, blocks: cBlock, quotes: `"'`, keywords: words("abstract and array as break case catch class const continue default do echo else elseif extends final finally fn for foreach function global if implements interface instanceof namespace new or private protected public readonly return static switch throw trait try use var while"), literals: cLiteral},
	".sh":        shLex,
	".bash":      shLex,
	".zsh":       shLex,
	".fish":      shLex,
	"makefile":   shLex,
	"dockerfile": dockerfileLex,
	".sql":       {comments: []string{"--"}, blocks: cBlock, quotes: `'"`, keywords: words(sqlKeys), literals: words("null true false"), caseFold: true},
	".css":       {blocks: cBlock, quotes: `"'`, literals: words("important inherit initial unset none auto")},
	".html":      markupLex,
	".htm":       markupLex,
	".xml":       markupLex,
	".svg":       markupLex,
	".json":      {quotes: `"`, literals: cLiteral},
	".yaml":      yamlLex,
	".yml":       yamlLex,
	".toml":      {comments: []string{"#"}, quotes: `"'`, raw: [][2]string{{`"""`, `"""`}, {"'''", "'''"}}, literals: words("true false")},
}

// LangToFile maps a fenced-code-block language hint (e.g. "go", "ts", "bash")
// to a synthetic filename recognized by Lines.
func LangToFile(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	switch l {
	case "":
		return ""
	case "golang":
		return "x.go"
	case "javascript":
		return "x.js"
	case "typescript":
		return "x.ts"
	case "python":
		return "x.py"
	case "rust":
		return "x.rs"
	case "shell", "console":
		return "x.sh"
	case "dockerfile", "docker":
		return "Dockerfile"
	case "makefile", "make":
		return "Makefile"
	case "csharp":
		return "x.cs"
	case "ruby":
		return "x.rb"
	case "kotlin":
		return "x.kt"
	}
	if strings.HasPrefix(l, ".") {
		return "x" + l
	}
	return "x." + l
}

func lexiconFor(file string) *lexicon {
	base := strings.ToLower(path.Base(file))
	if strings.HasPrefix(base, "dockerfile.") {
		return dockerfileLex
	}
	if lx, ok := lexicons[path.Ext(base)]; ok {
		return lx
	}
	return lexicons[base]
}

// Lines lexically syntax-highlights text for file, returning one escaped HTML fragment per line.
func Lines(file, text string) []string {
	lx := lexiconFor(file)
	if lx == nil {
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			lines[i] = html.EscapeString(l)
		}
		return lines
	}
	out := make([]string, 0, strings.Count(text, "\n")+1)
	var b strings.Builder
	emit := func(class, tok string) {
		for {
			part, rest, more := strings.Cut(tok, "\n")
			switch {
			case part == "":
			case class == "":
				b.WriteString(html.EscapeString(part))
			default:
				b.WriteString(`<span class="hl-`)
				b.WriteString(class)
				b.WriteString(`">`)
				b.WriteString(html.EscapeString(part))
				b.WriteString(`</span>`)
			}
			if !more {
				return
			}
			out = append(out, b.String())
			b.Reset()
			tok = rest
		}
	}
	plain := 0
	flush := func(i int) {
		if plain < i {
			emit("", text[plain:i])
		}
	}
	for i := 0; i < len(text); {
		b0 := text[i]
		if b0 < utf8.RuneSelf && lx.special[b0] {
			if class, end := lx.token(text, i); end > i {
				flush(i)
				emit(class, text[i:end])
				i, plain = end, end
				continue
			}
		}
		if b0 < utf8.RuneSelf {
			if !asciiWord[b0] {
				i++
				continue
			}
		} else {
			r, size := utf8.DecodeRuneInString(text[i:])
			if !isWord(r) {
				i += size
				continue
			}
		}
		end := i
		for end < len(text) {
			if c := text[end]; c < utf8.RuneSelf {
				if !asciiWord[c] {
					break
				}
				end++
				continue
			}
			r, size := utf8.DecodeRuneInString(text[end:])
			if !isWord(r) {
				break
			}
			end += size
		}
		word, class := text[i:end], ""
		lookup := word
		if lx.caseFold {
			lookup = strings.ToLower(word)
		}
		switch {
		case lx.keywords[lookup]:
			class = "k"
		case lx.literals[lookup]:
			class = "l"
		case strings.HasPrefix(text[end:], "("):
			class = "f"
		}
		if class != "" {
			flush(i)
			emit(class, word)
			plain = end
		}
		i = end
	}
	flush(len(text))
	return append(out, b.String())
}

func (lx *lexicon) token(text string, i int) (string, int) {
	rest := text[i:]
	for _, p := range lx.comments {
		if strings.HasPrefix(rest, p) {
			return "c", i + lineEnd(rest)
		}
	}
	for _, d := range lx.blocks {
		if strings.HasPrefix(rest, d[0]) {
			return "c", i + closing(rest, d, false)
		}
	}
	for _, d := range lx.raw {
		if strings.HasPrefix(rest, d[0]) {
			return "s", i + closing(rest, d, !lx.rawNoEscape)
		}
	}
	if lx.rustChars && rest[0] == '\'' {
		if len(rest) >= 3 && rest[1] != '\\' && rest[1] != '\n' && rest[2] == '\'' {
			return "s", i + 3
		}
		if len(rest) >= 4 && rest[1] == '\\' && rest[2] != '\n' && rest[3] == '\'' {
			return "s", i + 4
		}
	}
	if q := rest[0]; strings.IndexByte(lx.quotes, q) >= 0 {
		if lx.yamlQuotes && i > 0 && !strings.ContainsRune(" \t\n:,[{", rune(text[i-1])) {
			return "", i
		}
		end := 1
		escape := !(lx.singleNoEscape && q == '\'')
		for end < len(rest) && rest[end] != q && rest[end] != '\n' {
			if escape && rest[end] == '\\' && end+1 < len(rest) && rest[end+1] != '\n' {
				end++
			}
			end++
		}
		if end < len(rest) && rest[end] == q {
			end++
		}
		return "s", i + end
	}
	if rest[0] >= '0' && rest[0] <= '9' {
		end := 1
		for end < len(rest) {
			c := rest[end]
			if c == '.' && end+1 < len(rest) && rest[end+1] >= '0' && rest[end+1] <= '9' {
				end++
				continue
			}
			if c < utf8.RuneSelf {
				if !asciiWord[c] {
					break
				}
				end++
				continue
			}
			r, size := utf8.DecodeRuneInString(rest[end:])
			if !isWord(r) {
				break
			}
			end += size
		}
		return "n", i + end
	}
	return "", i
}

func isWord(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func lineEnd(s string) int {
	if n := strings.IndexByte(s, '\n'); n >= 0 {
		return n
	}
	return len(s)
}

func closing(s string, d [2]string, escape bool) int {
	if !escape {
		if idx := strings.Index(s[len(d[0]):], d[1]); idx >= 0 {
			return len(d[0]) + idx + len(d[1])
		}
		return len(s)
	}
	for i := len(d[0]); i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], d[1]) {
			return i + len(d[1])
		}
	}
	return len(s)
}
