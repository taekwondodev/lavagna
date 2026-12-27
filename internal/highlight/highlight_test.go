package highlight

import (
	"reflect"
	"testing"
)

func TestLinesColoursTokensPerLine(t *testing.T) {
	for _, c := range []struct {
		name, file, text string
		want             []string
	}{
		{"go", "store/store.go", "if err := os.WriteFile(p, b, 0o644); err != nil { // tronca\n\treturn \"a<b\\\"\" }",
			[]string{
				`<span class="hl-k">if</span> err := os.<span class="hl-f">WriteFile</span>(p, b, <span class="hl-n">0o644</span>); err != <span class="hl-l">nil</span> { <span class="hl-c">// tronca</span>`,
				"\t" + `<span class="hl-k">return</span> <span class="hl-s">&#34;a&lt;b\&#34;&#34;</span> }`,
			}},
		{"block comment and raw string across lines", "a.go", "/* uno\ndue */ x := `tre\nquattro`",
			[]string{
				`<span class="hl-c">/* uno</span>`,
				`<span class="hl-c">due */</span> x := <span class="hl-s">` + "`tre</span>",
				`<span class="hl-s">quattro` + "`</span>",
			}},
		{"python triple quotes and hash comments", "x.py", "def f():\n    \"\"\"doc\n    \"\"\" # nota",
			[]string{
				`<span class="hl-k">def</span> <span class="hl-f">f</span>():`,
				`    <span class="hl-s">&#34;&#34;&#34;doc</span>`,
				`<span class="hl-s">    &#34;&#34;&#34;</span> <span class="hl-c"># nota</span>`,
			}},
		{"unterminated string stops at the line end", "a.js", "const s = 'a\nlet",
			[]string{`<span class="hl-k">const</span> s = <span class="hl-s">&#39;a</span>`, `<span class="hl-k">let</span>`}},
		{"base name without extension", "Makefile", "install: # x",
			[]string{`install: <span class="hl-c"># x</span>`}},
		{"sql keywords in upper case", "q.sql", "SELECT 1 -- x",
			[]string{`<span class="hl-k">SELECT</span> <span class="hl-n">1</span> <span class="hl-c">-- x</span>`}},
		{"sql keywords in title case", "q.sql", "Select 1 From t",
			[]string{`<span class="hl-k">Select</span> <span class="hl-n">1</span> <span class="hl-k">From</span> t`}},
		{"dockerfile keywords", "Dockerfile.prod", "FROM alpine:3\nRUN echo ok",
			[]string{`<span class="hl-k">FROM</span> alpine:<span class="hl-n">3</span>`, `<span class="hl-k">RUN</span> echo ok`}},
		{"shell single quote has no backslash escape", "a.sh", "echo 'foo\\' bar",
			[]string{`echo <span class="hl-s">&#39;foo\&#39;</span> bar`}},
		{"yaml apostrophe in prose does not start string", "a.yaml", "msg: don't fail",
			[]string{`msg: don&#39;t fail`}},
		{"rust char literal double quote", "a.rs", `let c = '"'; let x = 1;`,
			[]string{`<span class="hl-k">let</span> c = <span class="hl-s">&#39;&#34;&#39;</span>; <span class="hl-k">let</span> x = <span class="hl-n">1</span>;`}},
		{"js template literal with escaped backtick", "a.js", "const s = `a \\` b`; let x = 1;",
			[]string{`<span class="hl-k">const</span> s = <span class="hl-s">` + "`a \\` b`" + `</span>; <span class="hl-k">let</span> x = <span class="hl-n">1</span>;`}},
		{"numbers keep multibyte runes whole", "a.go", "x := 3é + 1.5",
			[]string{`x := <span class="hl-n">3é</span> + <span class="hl-n">1.5</span>`}},
		{"html comment and attribute string", "index.html", `<!-- note --><div class="box">hi</div>`,
			[]string{`<span class="hl-c">&lt;!-- note --&gt;</span>&lt;<span class="hl-k">div</span> class=<span class="hl-s">&#34;box&#34;</span>&gt;hi&lt;/<span class="hl-k">div</span>&gt;`}},
		{"unknown language is only escaped", "notes.txt", "if <x> // y\n",
			[]string{"if &lt;x&gt; // y", ""}},
	} {
		if got := Lines(c.file, c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
