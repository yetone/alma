package parser

import (
	"strings"
	"testing"
)

func TestDirectiveNamesAliasesAndTitles(t *testing.T) {
	cases := []struct {
		in, name, title string
	}{
		{":::details More", "details", "More"},
		{":::fold", "details", ""},
		{":::tabs", "tabs", ""},
		{":::tab[One]", "tab", "One"},
		{":::columns", "columns", ""},
		{":::column Two", "column", "Two"},
		{":::cards", "cards", ""},
		{":::grid", "cards", ""},
		{":::card Card title", "card", "Card title"},
		{":::stats", "stats", ""},
		{":::metrics", "stats", ""},
		{":::tree", "tree", ""},
		{"::::TABS", "tabs", ""},
		{":::details[]", "details", ""},
	}
	for _, tc := range cases {
		t.Run(tc.in, func(t *testing.T) {
			closer := ":::"
			if strings.HasPrefix(tc.in, "::::") {
				closer = "::::"
			}
			d := Parse(tc.in + "\nbody\n" + closer + "\n")
			if d.Len() < 3 {
				t.Fatalf("blocks = %d, want a directive and its body", d.Len())
			}
			b := d.Block(1)
			if b.Kind != Directive {
				t.Fatalf("block 1 = %v, want directive", b.Kind)
			}
			if b.Directive != tc.name || b.Title != tc.title {
				t.Fatalf("directive = %q title = %q, want %q %q", b.Directive, b.Title, tc.name, tc.title)
			}
			if b.Open {
				t.Fatalf("closed directive is open")
			}
			if d.Len() != 3 || d.Block(2).Kind != Paragraph || d.Lines(2) != "body\n" {
				t.Fatalf("body = %q blocks = %d", d.Lines(2), d.Len())
			}
		})
	}
}

func TestDirectiveNestingAndColonMatching(t *testing.T) {
	src := "::::cards\n:::card A\none\n:::\n:::card B\ntwo\n:::\n::::\n"
	d := Parse(src)
	if d.Block(1).Kind != Directive || d.Block(1).Directive != "cards" {
		t.Fatalf("outer = %+v", d.Block(1))
	}
	var cards []int
	for j := 2; j < d.Block(1).Next; j = d.Block(j).Next {
		if d.Block(j).Kind == Directive && d.Block(j).Directive == "card" {
			cards = append(cards, j)
		}
	}
	if len(cards) != 2 {
		t.Fatalf("cards = %d, want 2 (blocks: %d)", len(cards), d.Len())
	}
	if got := d.Lines(cards[0] + 1); got != "one\n" {
		t.Fatalf("first card body = %q", got)
	}
	if got := d.Lines(cards[1] + 1); got != "two\n" {
		t.Fatalf("second card body = %q", got)
	}

	// A closer with no equal count closes the innermost directive with fewer
	// colons; a closer equal to the outer one closes both.
	src = ":::details\n::::tabs\nbody\n:::::\n:::\n"
	d = Parse(src)
	if d.Len() < 2 || d.Block(1).Directive != "details" || d.Block(1).Open {
		t.Fatalf("outer directive: %+v", d.Block(1))
	}
	if d.Len() != 4 || d.Block(2).Directive != "tabs" || d.Block(2).Open {
		t.Fatalf("inner directive: %+v", d.Block(2))
	}
}

func TestDirectiveUnknownAndCodeIsolation(t *testing.T) {
	for _, src := range []string{
		":::spoiler\nhidden\n:::\n",
		":::note Title\nbody\n:::\n",
		":::warning Title\nbody\n:::\n",
		":::steps\n- one\n:::\n",
		":::details:\nbody\n",
		"::details\nbody\n",
		"```md\n:::details\nbody\n:::\n```\n",
		"    :::details\n    body\n",
	} {
		d := Parse(src)
		for i := 1; i < d.Len(); i++ {
			if d.Block(i).Kind == Directive {
				t.Fatalf("%q parsed a directive: %+v", src, d.Block(i))
			}
		}
	}
	d := Parse("```md\n:::details\nbody\n:::\n```\n")
	if d.Block(1).Kind != CodeBlock || !strings.Contains(d.Lines(1), ":::details") {
		t.Fatalf("fenced code = %+v %q", d.Block(1), d.Lines(1))
	}
}

func TestDirectiveStreaming(t *testing.T) {
	d := New(Default)
	d.SetStreaming(true)
	src := ":::details Title\nhello\n:::\n\n:::cards\n:::card A\none\n:::\n:::\n"
	for k := 0; k < len(src); k++ {
		d.Append(src[k : k+1])
		if d.Len() == 0 {
			t.Fatal("empty document")
		}
	}
	if d.Block(1).Kind != Directive || d.Block(1).Directive != "details" || d.Block(1).Title != "Title" || d.Block(1).Open {
		t.Fatalf("first directive = %+v", d.Block(1))
	}
	var cards int
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == Directive && d.Block(i).Directive == "cards" {
			cards = i
		}
	}
	if cards == 0 || d.Block(cards).Open {
		t.Fatalf("cards directive = %+v", d.Block(cards))
	}
	if got := d.Lines(cards + 2); got != "one\n" {
		t.Fatalf("card body = %q", got)
	}

	inc := New(Default)
	inc.Set(":::details\nhello\n")
	if inc.Block(1).Kind != Directive || !inc.Block(1).Open {
		t.Fatalf("incremental open directive = %+v", inc.Block(1))
	}
	inc.Set(":::details\nhello\n:::\n")
	if inc.Block(1).Kind != Directive || inc.Block(1).Open {
		t.Fatalf("incremental closed directive = %+v", inc.Block(1))
	}
	inc.Edit(0, 0, "before\n\n")
	if inc.Len() < 4 || inc.Block(1).Kind != Paragraph || inc.Block(2).Kind != Directive {
		t.Fatalf("incremental edit blocks = %d: %+v %+v", inc.Len(), inc.Block(1), inc.Block(2))
	}
}

func TestBareMathEnvironments(t *testing.T) {
	envs := []string{
		"equation", "align", "align*", "gather", "gather*", "multline",
		"cases", "matrix", "pmatrix", "bmatrix",
	}
	for _, env := range envs {
		t.Run(env, func(t *testing.T) {
			src := `\begin{` + env + "}\nx = 1\n" + `\end{` + env + "}\n"
			d := Parse(src)
			if d.Len() != 2 || d.Block(1).Kind != MathBlock {
				t.Fatalf("blocks = %d, block 1 = %+v", d.Len(), d.Block(1))
			}
			if d.Block(1).Open {
				t.Fatalf("closed math environment is open")
			}
			got := d.Lines(1)
			if !strings.Contains(got, `\begin{`+env+`}`) || !strings.Contains(got, `\end{`+env+`}`) {
				t.Fatalf("TeX = %q, want begin and end preserved", got)
			}
		})
	}
	if d := Parse("\\begin{document}\nhello\n\\end{document}\n"); d.Len() == 0 || d.Block(1).Kind == MathBlock {
		t.Fatalf("document environment parsed as math: %+v", d.Block(1))
	}

	d := New(Default)
	d.SetStreaming(true)
	src := "\\begin{align*}\nx = 1\n\\end{align*}\n"
	for k := 0; k < len(src); k++ {
		d.Append(src[k : k+1])
	}
	if d.Block(1).Kind != MathBlock || d.Block(1).Open {
		t.Fatalf("streamed math block = %+v", d.Block(1))
	}
}
