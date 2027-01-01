package app

import "testing"

// mathCorpus is common LaTeX as models and papers write it; every entry
// must parse, or the whole formula falls back to its TeX source
// (Discord: WSFcloud, a \notin in a sum's limit).
var mathCorpus = []string{
	// the report
	`= \frac{1}{f} \sum_{g\notin\Phi} \sum_{\chi\in\hat G} \chi(g) w(g)`,
	`\sum_{g\not\in\Phi} \overline{\chi(g)}`,
	// Greek
	`\alpha\beta\gamma\delta\epsilon\varepsilon\zeta\eta\theta\vartheta\iota\kappa\lambda\mu\nu\xi\pi\varpi\rho\varrho\sigma\varsigma\tau\upsilon\phi\varphi\chi\psi\omega`,
	`\Gamma\Delta\Theta\Lambda\Xi\Pi\Sigma\Upsilon\Phi\Psi\Omega`,
	`\varGamma\varDelta\varTheta\varLambda\varXi\varPi\varSigma\varUpsilon\varPhi\varPsi\varOmega`,
	`\digamma\varkappa`,
	// accents, braced and not
	`\hat G \hat{G} \hat{x} \bar x \bar{x} \tilde a \tilde{a} \vec v \vec{v} \dot x \ddot{x} \check c \breve b \acute a \grave a \mathring A`,
	`\widehat{ABC} \widetilde{xyz} \overline{AB} \underline{x} \overrightarrow{AB} \overleftarrow{AB}`,
	`\hat\chi \bar\Phi \tilde\psi`,
	// relations and negations
	`a \notin B, a \not\in B, a \ni b, a \not= b, a \neq b, a \ne b, A \nsubseteq B, A \subsetneq B, a \nleq b, a \ngeq b`,
	`\leq \geq \le \ge \ll \gg \approx \sim \simeq \cong \equiv \propto \perp \parallel \mid \nmid \subset \supset \subseteq \supseteq \in \ni`,
	`\to \mapsto \rightarrow \leftarrow \Rightarrow \Leftarrow \Leftrightarrow \iff \implies \longrightarrow \hookrightarrow \uparrow`,
	// big operators
	`\sum_{i=1}^{n} i^2 = \frac{n(n+1)(2n+1)}{6}`,
	`\prod_{p \text{ prime}} \frac{1}{1-p^{-s}} = \sum_{n\ge1} n^{-s}`,
	`\int_0^\infty e^{-x^2}\,dx = \frac{\sqrt\pi}{2}`,
	`\iint_D f \, dA, \oint_C F\cdot dr, \iiint_V`,
	`\bigcup_{i\in I} A_i \bigcap_{j} B_j \bigoplus_k V_k \bigotimes \coprod \bigvee \bigwedge`,
	`\lim_{n\to\infty} \left(1+\frac1n\right)^n = e`,
	`\sum_{\substack{0<i<m\\0<j<n}} P(i,j)`,
	`\sum\limits_{k} a_k \quad \int\nolimits_a^b`,
	// fractions, roots
	`\frac{a}{b} \dfrac{a}{b} \tfrac12 \frac 1 2 \cfrac{1}{1+\cfrac{1}{x}}`,
	`\sqrt{2} \sqrt[3]{x} \binom{n}{k} \tbinom nk {n \choose k}`,
	// delimiters
	`\left( \frac{a}{b} \right) \left[ x \right] \left\{ y \right\} \left| z \right| \left\| v \right\| \left\langle u, v \right\rangle \left. f \right|_0^1`,
	`\left\lfloor x \right\rfloor \left\lceil y \right\rceil \bigl( \bigr) \Bigl[ \Bigr] \biggl\{ \biggr\}`,
	`\left( a \middle| b \right)`,
	`|x| \|v\| \lvert x \rvert \lVert v \rVert`,
	// fonts
	`\mathbb{R}^n \mathbb{Z} \mathbb N \mathcal{O}(n) \mathfrak{g} \mathscr{L} \mathbf{x} \boldsymbol{\mu} \mathrm{d}x \mathsf{T} \mathtt{f} \mathit{ab}`,
	`\R \N \Z \Q \C`,
	`\operatorname{tr}(A) \operatorname{rank} M \operatorname*{arg\,max}_x f(x)`,
	`\sin x \cos x \tan\theta \log_2 n \ln x \exp(x) \det A \dim V \ker f \max_i \min_j \sup \inf \gcd(a,b) \Pr[X]`,
	`\text{if } x > 0 \textbf{bold} \textit{it} \mathrm{const}`,
	// environments
	"\\begin{aligned} a &= b + c \\\\ &= d \\end{aligned}",
	"\\begin{align} x &= 1 \\\\ y &= 2 \\end{align}",
	"\\begin{cases} 1 & x > 0 \\\\ 0 & \\text{otherwise} \\end{cases}",
	"\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix} \\begin{bmatrix} 1 & 0 \\\\ 0 & 1 \\end{bmatrix} \\begin{vmatrix} a & b \\\\ c & d \\end{vmatrix}",
	"\\begin{array}{c|c} a & b \\\\ \\hline c & d \\end{array}",
	"\\begin{gathered} a \\\\ b \\end{gathered}",
	"\\begin{split} f(x) &= x^2 \\\\ &= x \\cdot x \\end{split}",
	"\\begin{equation} E = mc^2 \\end{equation}",
	"\\begin{matrix} 1 & 2 \\\\ 3 & 4 \\end{matrix}",
	// misc
	`\infty \partial \nabla \forall \exists \nexists \emptyset \varnothing \neg \wedge \vee \cap \cup \setminus \times \div \pm \mp \cdot \circ \bullet \star \ast \oplus \otimes \dagger \ell \hbar \Re \Im \aleph \wp \angle \triangle \square \top \bot \vdash \models`,
	`\ldots \cdots \vdots \ddots \dots`,
	`x' f''(x) a^{b^c} x_{i_j} {}^{14}C`,
	`\overbrace{a+b}^{n} \underbrace{c+d}_{m}`,
	`\stackrel{?}{=} \overset{def}{=} \underset{x}{\arg\min}`,
	`\boxed{x=1}`,
	`\phantom{x} \hspace{1em} \quad \qquad \, \; \! \:`,
	`\color{red}{x} \textcolor{blue}{y}`,
	`a \bmod b, a \pmod{n}, a \mod n`,
	`\xrightarrow{f} \xleftarrow[g]{}`,
	`\tag{1} x`,
	`\nonumber x`,
	`\big( \Big( \bigg( \Bigg(`,
	`\langle x \rangle \lceil x \rceil \lfloor x \rfloor`,
	`\{ x \mid x > 0 \}`,
	`\% \$ \& \# \_ \{ \}`,
	`\lVert x \rVert_2^2`,
	`\mathbb{E}[X] = \sum_x x\,P(X=x)`,
	`\frac{\partial^2 u}{\partial t^2} = c^2 \nabla^2 u`,
	`\hat{\beta} = (X^\top X)^{-1} X^\top y`,
	`f: \mathbb{R} \to \mathbb{R}, \; x \mapsto x^2`,
	`\int\!\!\int`,
	`\displaystyle\sum_{n=1}^\infty \frac{1}{n^2} = \frac{\pi^2}{6}`,
	`\vec{a} \cdot \vec{b} = |\vec a||\vec b|\cos\theta`,
	`\varepsilon > 0 \;\exists\, \delta > 0`,
	`\sum_{\chi \bmod q} \chi(n)\overline{\chi}(m)`,
	`\frac{1}{|G|}\sum_{g\in G}\chi(g)\overline{\psi(g)}`,
	`\cancel{x} \bcancel{y} \xcancel{z} \sout{w}`,
	`\overleftrightarrow{AB} \underrightarrow{x} \underleftarrow{x} \widecheck{x} \underbar{x}`,
	`\imath \jmath \Alpha \Beta \Bbbk \enspace \strut \mathstrut \slash`,
	`a \coloneqq b \eqqcolon c`,
	`\hspace{1em} \kern3mu \mkern-2mu \hskip 2pt \mspace{6mu}`,
	`{a \over b} {a \atop b} {n \brack k} {n \brace k}`,
	`\xRightarrow{x} \xLeftarrow{y} \xleftrightarrow{z} \xmapsto{w} \xlongequal{=} \xhookrightarrow{h}`,
	`\smash[b]{y} \hphantom{x} \vphantom{X} \mathllap{/} \mathrlap{x}`,
	`\mathfrak{A} \mathfrak{so}(3) \frak g`,
}

func TestMathCorpusParses(t *testing.T) {
	for _, tex := range mathCorpus {
		if _, ok := mathParse(tex); !ok {
			t.Errorf("does not parse: %s", tex)
		}
		if b, ok := mathLayout(tex, 15, true); !ok || b.w <= 0 {
			t.Errorf("does not lay out: %s", tex)
		}
	}
}

// A bracket on the line after \\ opens the next row, as a commutator's or an
// interval's does: taken for the length of \\[4pt], it went missing with
// everything in it. A length is still one, past a space too.
func TestMathRowStartsWithBracket(t *testing.T) {
	for _, c := range []struct{ tex, same string }{
		{"\\begin{aligned}\n[A, B] &= C \\\\\n[B, C] &= A\n\\end{aligned}", `\begin{aligned} [A, B] &= C \\ {}[B, C] &= A \end{aligned}`},
		{`\begin{cases} 0 & x < 0 \\ [x] & x \ge 0 \end{cases}`, `\begin{cases} 0 & x < 0 \\ {}[x] & x \ge 0 \end{cases}`},
		{`\begin{matrix} [0, 1) \\ [1, 2) \end{matrix}`, `\begin{matrix} [0, 1) \\ {}[1, 2) \end{matrix}`},
		{`\sum_{\substack{i < n \\ [i] = 0}} i`, `\sum_{\substack{i < n \\ {}[i] = 0}} i`},
		{`a \\ [b]`, `a \\ {}[b]`},
		{`\begin{matrix} a \\[4pt] b \end{matrix}`, `\begin{matrix} a \\ b \end{matrix}`},
		{`\begin{matrix} a \\[0.5\baselineskip] b \end{matrix}`, `\begin{matrix} a \\ b \end{matrix}`},
		{"\\begin{matrix} a \\\\ [4pt] b \\\\\n[-0.5em] c \\end{matrix}", `\begin{matrix} a \\ b \\ c \end{matrix}`},
	} {
		got, ok := mathLayout(c.tex, 15, true)
		want, wantOK := mathLayout(c.same, 15, true)
		if !ok || !wantOK {
			t.Errorf("does not parse: %s (%v), %s (%v)", c.tex, ok, c.same, wantOK)
			continue
		}
		if got.w != want.w || got.h != want.h || len(got.items) != len(want.items) {
			t.Errorf("%s\nlays out %d items, %g × %g; want %d, %g × %g", c.tex, len(got.items), got.w, got.h, len(want.items), want.w, want.h)
		}
	}
}
