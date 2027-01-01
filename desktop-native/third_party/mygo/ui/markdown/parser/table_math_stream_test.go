package parser

import (
	"strings"
	"testing"
)

// tableMathDocs are tables whose cells hold inline math, as a model
// writes them: a reply streamed into the document must end as the same
// table the whole text parses to.
var tableMathDocs = []string{
	"前五项如下：\n\n| n | 序列 | 和 |\n|---|---|---|\n| 1 | $1,1,1,1,1,1$ | $6$ |\n| 2 | $1,2,1,2,1,2$ | $9$ |\n\n所以和是 $15$。\n",
	"前五项如下：\n| n | 序列 | 和 |\n| :-: | :-- | --: |\n| 1 | $1,1,1,1,1,1$ | $6$ |\n| 2 | $a_1 = 1$ | $\\sum a_i$ |\n",
	"| 序列 | 说明 |\n|------|------|\n| $1,1,1,1,1,1$ | 全是 1 |\n| $1,2,3$ | 递增 |\n",
	"Some $x$ text\n\n| $a$ | $b$ |\n| --- | --- |\n| $1,1$ | $2$ |\n",
}

func countKind(d *Document, k Kind) int {
	n := 0
	for i := 0; i < d.Len(); i++ {
		if d.Block(i).Kind == k {
			n++
		}
	}
	return n
}

func TestTableMathStreamed(t *testing.T) {
	ext := Default | ExtDollarMath
	for _, src := range tableMathDocs {
		whole := New(ext)
		whole.Set(src)
		if countKind(whole, Table) != 1 || !strings.Contains(whole.HTML(), `<span class="math inline">`) {
			t.Fatalf("%q: %d tables parsed whole, want 1:\n%s", src, countKind(whole, Table), whole.HTML())
		}
		want := whole.HTML()
		for size := 1; size <= 9; size++ {
			for _, viaSet := range []bool{false, true} {
				d := New(ext)
				d.SetStreaming(true)
				shown := ""
				for i := 0; i < len(src); i += size {
					j := min(i+size, len(src))
					if viaSet {
						shown = src[:j]
						d.Set(shown)
					} else {
						d.Append(src[i:j])
					}
					_ = d.HTML() // a frame reads it as it streams
				}
				if got := d.HTML(); got != want && strings.Count(got, "<table>") != 1 {
					t.Errorf("%q streamed in %d-byte chunks (Set %v), still streaming: no table:\n%s", src, size, viaSet, got)
				}
				d.SetStreaming(false)
				if got := d.HTML(); got != want {
					t.Errorf("%q streamed in %d-byte chunks (Set %v):\n got %s\nwant %s", src, size, viaSet, got, want)
				}
			}
		}
	}
}

// A single $ before a digit opens math when a dollar closes it before
// the next, as remark-math reads $1,1,1$; money stays text, also while
// it is being written.
func TestDollarMathDigits(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"$1,1,1,1,1,1$", `<p><span class="math inline">1,1,1,1,1,1</span></p>`},
		{"和是 $15$。", `<p>和是 <span class="math inline">15</span>。</p>`},
		{"| a |\n| - |\n| $1,1$ |", `<span class="math inline">1,1</span>`},
		{"costs $5 and $10 today", "<p>costs $5 and $10 today</p>"},
		{"from $5 to $x$", `<p>from $5 to <span class="math inline">x</span></p>`},
		{"$5/$10", "<p>$5/$10</p>"},
		{"$5-$10", "<p>$5-$10</p>"},
	} {
		d := New(Default | ExtDollarMath)
		d.Set(c.src)
		if got := d.HTML(); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %s, want %s", c.src, got, c.want)
		}
	}
	d := New(Default | ExtDollarMath)
	d.SetStreaming(true)
	d.Set("it costs $5 and")
	if got := d.HTML(); strings.Contains(got, "math") {
		t.Errorf("money being written shows as math: %s", got)
	}
}

// ExtDollarTeX reads a formula between single dollars where it can be
// nothing else, wherever a model writes it, and leaves money, shell
// variables and paths as text.
func TestDollarTeX(t *testing.T) {
	math := func(tex string) string { return `<span class="math inline">` + tex + `</span>` }
	for _, c := range []struct{ src, want string }{
		{"**C（$^{14}\\text{C}$）原子**", math("^{14}\\text{C}")},
		{"态 $|1\\rangle$ 和 $\\pi/2$ 脉冲", math("|1\\rangle") + " 和 " + math("\\pi/2")},
		{"$a_1 = 1$, $2a_n$ and $E = mc^2$.", math("a_1 = 1") + ", " + math("2a_n") + " and " + math("E = mc^2") + "."},
		{"at $500\\,\\text{nm}$, $sin\\theta$", math("500\\,\\text{nm}") + ", " + math("sin\\theta")},
		{"- $\\{1, 2\\}$", math("\\{1, 2\\}")},
		{"| a | b |\n| - | - |\n| $x^2$ | $5 |", "<td>" + math("x^2") + "</td>"},
		{"from $5 to $x^2$", "from $5 to " + math("x^2")},
		{"$$x$$", "x"},
	} {
		d := New(Default | ExtDollarTeX)
		d.Set(c.src)
		if got := d.HTML(); !strings.Contains(got, c.want) {
			t.Errorf("%q: got %s, want %s", c.src, got, c.want)
		}
	}
	for _, src := range []string{
		"costs $5 and $10 today", "$5/$10", "US$5 and C$6^2", "$5-$10", "$1,000$", "$x$ and $x = y$",
		"echo $HOME/$PATH_A/$B", "$HOME_DIR/$", "$PATH_A_B$", "$a,$b", "${A}/${B}", "$x_1 and $y_1", "$x_1,$y_1",
		"$env:APPDATA\\x and $HOME\\bin", "a$b^2$", "$ x^2$", "$x^2 $", "$x^2\nand$", "\\$x^2$", "`$x^2$`", "$x^2 `a$`",
	} {
		for _, streaming := range []bool{false, true} {
			d := New(Default | ExtDollarTeX)
			d.SetStreaming(streaming)
			d.Set(src + ".")
			if got := d.HTML(); strings.Contains(got, "math") {
				t.Errorf("%q (streaming %v) shows as math: %s", src, streaming, got)
			}
		}
	}
}

// A reply streamed in pieces ends as the whole text does; a formula shows
// as one from its first command on, and money never does on the way.
func TestDollarTeXStreamed(t *testing.T) {
	const ext = Default | ExtDollarTeX
	src := "态 $|1\\rangle$ 用 **$\\pi/2$** 脉冲。\n\n| 式 | 价 |\n| - | - |\n| $x_1^2$ | $5 |\n\nIt costs $5 and $10, in $HOME/$PATH_A/$B or $env:APPDATA\\x.\n"
	whole := New(ext)
	whole.Set(src)
	want := whole.HTML()
	if n := strings.Count(want, `class="math inline"`); n != 3 {
		t.Fatalf("%d formulas, want 3: %s", n, want)
	}
	for size := 1; size <= 9; size++ {
		d := New(ext)
		d.SetStreaming(true)
		for i := 0; i < len(src); i += size {
			d.Append(src[i:min(i+size, len(src))])
			if n := strings.Count(d.HTML(), `class="math inline"`); n > 3 {
				t.Fatalf("%d-byte chunks, after %q: %d formulas", size, src[:min(i+size, len(src))], n)
			}
		}
		d.SetStreaming(false)
		if got := d.HTML(); got != want {
			t.Errorf("%d-byte chunks:\n got %s\nwant %s", size, got, want)
		}
	}
	d := New(ext)
	d.SetStreaming(true)
	for text, math := range map[string]bool{"so $\\pi": true, "so $x^2 +": true, "so $": false, "so $x": false, "so $x_1 =": false, "so $x_{1}": true, "so $5 for x^2": false, "in $HOME\\bin": false, "in $env:TEMP\\a": false} {
		d.Set(text)
		if got := d.HTML(); strings.Contains(got, "math") != math {
			t.Errorf("%q being written: math %v, want %v: %s", text, !math, math, got)
		}
	}
}
