package app

// Graphviz DOT fences: a practical DOT subset translated to Mermaid
// flowchart syntax and laid out by the native merParse pipeline, with
// zoom, pan, source and copy controls.

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

type dotNode struct {
	id, label, shape string
}

type dotEdge struct {
	from, to, label string
	directed        bool
}

type dotCluster struct {
	name  string
	nodes []string
}

type dotGraph struct {
	directed bool
	rankdir  string
	nodes    map[string]*dotNode
	order    []string
	edges    []dotEdge
	clusters []dotCluster
}

type dotTok struct {
	kind byte // w word, q quoted, h html, p punctuation/arrow, e eof
	text string
}

type dotLexer struct {
	src string
	at  int
}

func (l *dotLexer) skip() error {
	for l.at < len(l.src) {
		if unicode.IsSpace(rune(l.src[l.at])) {
			l.at++
			continue
		}
		if strings.HasPrefix(l.src[l.at:], "//") {
			l.at += 2
			for l.at < len(l.src) && l.src[l.at] != '\n' {
				l.at++
			}
			continue
		}
		if strings.HasPrefix(l.src[l.at:], "/*") {
			end := strings.Index(l.src[l.at+2:], "*/")
			if end < 0 {
				return fmt.Errorf("unterminated comment")
			}
			l.at += 2 + end + 2
			continue
		}
		if l.src[l.at] == '#' {
			for l.at < len(l.src) && l.src[l.at] != '\n' {
				l.at++
			}
			continue
		}
		break
	}
	return nil
}

func (l *dotLexer) next() (dotTok, error) {
	if err := l.skip(); err != nil {
		return dotTok{}, err
	}
	if l.at >= len(l.src) {
		return dotTok{kind: 'e'}, nil
	}
	c := l.src[l.at]
	if c == '"' {
		l.at++
		var b strings.Builder
		for l.at < len(l.src) {
			ch := l.src[l.at]
			l.at++
			if ch == '\\' && l.at < len(l.src) {
				switch l.src[l.at] {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				case '"', '\\':
					b.WriteByte(l.src[l.at])
				default:
					b.WriteByte('\\')
					b.WriteByte(l.src[l.at])
				}
				l.at++
				continue
			}
			if ch == '"' {
				return dotTok{kind: 'q', text: b.String()}, nil
			}
			b.WriteByte(ch)
		}
		return dotTok{}, fmt.Errorf("unterminated string")
	}
	if c == '<' {
		depth := 0
		start := l.at
		for l.at < len(l.src) {
			if l.src[l.at] == '<' {
				depth++
			} else if l.src[l.at] == '>' {
				depth--
				if depth == 0 {
					l.at++
					return dotTok{kind: 'h', text: dotHTMLText(l.src[start:l.at])}, nil
				}
			}
			l.at++
		}
		return dotTok{}, fmt.Errorf("unterminated HTML label")
	}
	if strings.HasPrefix(l.src[l.at:], "->") || strings.HasPrefix(l.src[l.at:], "--") {
		t := l.src[l.at : l.at+2]
		l.at += 2
		return dotTok{kind: 'p', text: t}, nil
	}
	if strings.IndexByte("{}[]=;,:", c) >= 0 {
		l.at++
		return dotTok{kind: 'p', text: string(c)}, nil
	}
	start := l.at
	for l.at < len(l.src) {
		r := rune(l.src[l.at])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '-' || r >= 0x80 {
			l.at++
			continue
		}
		break
	}
	if l.at == start {
		l.at++
		return dotTok{}, fmt.Errorf("unexpected character")
	}
	return dotTok{kind: 'w', text: l.src[start:l.at]}, nil
}

func dotHTMLText(s string) string {
	s = strings.TrimPrefix(s, "<")
	s = strings.TrimSuffix(s, ">")
	s = strings.NewReplacer("<br/>", "\n", "<br />", "\n", "<br>", "\n", "</p>", "\n").Replace(s)
	var b strings.Builder
	in := false
	for _, r := range s {
		switch r {
		case '<':
			in = true
		case '>':
			in = false
		default:
			if !in {
				b.WriteRune(r)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

type dotParser struct {
	l            *dotLexer
	tok          dotTok
	have         bool
	g            *dotGraph
	defaultNode  map[string]string
	defaultEdge  map[string]string
	graphAttrs   map[string]string
	clusterStack []int
}

func (p *dotParser) peek() (dotTok, error) {
	if !p.have {
		t, err := p.l.next()
		if err != nil {
			return dotTok{}, err
		}
		p.tok, p.have = t, true
	}
	return p.tok, nil
}

func (p *dotParser) take() (dotTok, error) {
	t, err := p.peek()
	p.have = false
	return t, err
}

func (p *dotParser) isPunct(s string) bool {
	return p.have && p.tok.kind == 'p' && p.tok.text == s
}

func (p *dotParser) expectPunct(s string) error {
	t, err := p.take()
	if err != nil {
		return err
	}
	if t.kind != 'p' || t.text != s {
		return fmt.Errorf("expected %s", s)
	}
	return nil
}

func dotToMermaid(source string) (string, bool) {
	if len(source) > 2*1024*1024 || strings.TrimSpace(source) == "" {
		return "", false
	}
	l := &dotLexer{src: source}
	p := &dotParser{
		l: l, g: &dotGraph{nodes: map[string]*dotNode{}},
		defaultNode: map[string]string{}, defaultEdge: map[string]string{}, graphAttrs: map[string]string{},
	}
	t, err := p.take()
	if err != nil {
		return "", false
	}
	if t.kind == 'w' && strings.EqualFold(t.text, "strict") {
		t, err = p.take()
		if err != nil {
			return "", false
		}
	}
	if t.kind != 'w' || !strings.EqualFold(t.text, "digraph") && !strings.EqualFold(t.text, "graph") {
		return "", false
	}
	p.g.directed = strings.EqualFold(t.text, "digraph")
	if nt, err := p.peek(); err == nil && nt.kind != 'p' {
		_, _ = p.take() // optional graph id
	}
	if err := p.expectPunct("{"); err != nil {
		return "", false
	}
	if !p.parseBlock(0) {
		return "", false
	}
	if len(p.g.nodes) == 0 || len(p.g.nodes) > 4096 || len(p.g.edges) > 16384 {
		return "", false
	}
	if p.g.rankdir == "" {
		p.g.rankdir = "TB"
	}
	if strings.EqualFold(p.g.rankdir, "TB") {
		p.g.rankdir = "TD"
	}
	p.g.rankdir = strings.ToUpper(p.g.rankdir)
	switch p.g.rankdir {
	case "LR", "RL", "TD", "BT":
	default:
		p.g.rankdir = "TD"
	}
	return dotEmitMermaid(p.g), true
}

func (p *dotParser) parseBlock(depth int) bool {
	if depth > 64 {
		return false
	}
	for {
		t, err := p.peek()
		if err != nil {
			return false
		}
		if t.kind == 'e' {
			return depth > 0
		}
		if t.kind == 'p' && t.text == "}" {
			if depth == 0 {
				return true
			}
			_, _ = p.take()
			if len(p.clusterStack) > 0 {
				p.clusterStack = p.clusterStack[:len(p.clusterStack)-1]
			}
			return true
		}
		if t.kind == 'p' && (t.text == ";" || t.text == ",") {
			_, _ = p.take()
			continue
		}
		if t.kind == 'w' && strings.EqualFold(t.text, "subgraph") {
			_, _ = p.take()
			name := ""
			if nt, err := p.peek(); err == nil && nt.kind != 'p' {
				name = nt.text
				_, _ = p.take()
			}
			if err := p.expectPunct("{"); err != nil {
				return false
			}
			if name == "" {
				name = fmt.Sprintf("subgraph%d", len(p.g.clusters)+1)
			}
			p.g.clusters = append(p.g.clusters, dotCluster{name: name})
			p.clusterStack = append(p.clusterStack, len(p.g.clusters)-1)
			if !p.parseBlock(depth + 1) {
				return false
			}
			continue
		}
		if t.kind == 'w' && (strings.EqualFold(t.text, "graph") || strings.EqualFold(t.text, "node") || strings.EqualFold(t.text, "edge")) {
			kind := strings.ToLower(t.text)
			_, _ = p.take()
			attrs := map[string]string{}
			if nt, err := p.peek(); err == nil && nt.kind == 'p' && nt.text == "[" {
				attrs = p.parseAttrs()
			}
			switch kind {
			case "graph":
				for k, v := range attrs {
					p.graphAttrs[strings.ToLower(k)] = v
					if strings.EqualFold(k, "rankdir") {
						p.g.rankdir = v
					}
				}
			case "node":
				for k, v := range attrs {
					p.defaultNode[strings.ToLower(k)] = v
				}
			case "edge":
				for k, v := range attrs {
					p.defaultEdge[strings.ToLower(k)] = v
				}
			}
			continue
		}
		if t.kind == 'w' && strings.EqualFold(t.text, "rankdir") {
			_, _ = p.take()
			if eq, err := p.peek(); err == nil && eq.kind == 'p' && eq.text == "=" {
				_, _ = p.take()
				if val, err := p.take(); err == nil && val.kind != 'p' {
					p.g.rankdir = val.text
				}
			}
			continue
		}
		if !p.parseNodeOrEdge() {
			// Skip an unknown statement to the next separator or block end.
			for {
				nt, err := p.peek()
				if err != nil || nt.kind == 'e' {
					return false
				}
				if nt.kind == 'p' && (nt.text == ";" || nt.text == "}") {
					break
				}
				_, _ = p.take()
			}
		}
	}
}

func (p *dotParser) parseAttrs() map[string]string {
	out := map[string]string{}
	if !p.isPunct("[") {
		return out
	}
	_, _ = p.take()
	for {
		t, err := p.peek()
		if err != nil || t.kind == 'e' {
			return out
		}
		if t.kind == 'p' && t.text == "]" {
			_, _ = p.take()
			return out
		}
		if t.kind == 'p' && (t.text == "," || t.text == ";") {
			_, _ = p.take()
			continue
		}
		key, err := p.take()
		if err != nil || key.kind == 'p' {
			return out
		}
		val := "true"
		if eq, err := p.peek(); err == nil && eq.kind == 'p' && eq.text == "=" {
			_, _ = p.take()
			if vt, err := p.take(); err == nil && vt.kind != 'p' {
				val = vt.text
			}
		}
		out[strings.ToLower(key.text)] = val
	}
}

func (p *dotParser) node(id string, attrs map[string]string) *dotNode {
	n := p.g.nodes[id]
	if n == nil {
		n = &dotNode{id: id, label: id, shape: p.defaultNode["shape"]}
		if l := p.defaultNode["label"]; l != "" {
			n.label = l
		}
		if n.label == "" {
			n.label = id
		}
		if n.shape == "" {
			n.shape = "rect"
		}
		p.g.nodes[id] = n
		p.g.order = append(p.g.order, id)
		if len(p.clusterStack) > 0 {
			ci := p.clusterStack[len(p.clusterStack)-1]
			p.g.clusters[ci].nodes = append(p.g.clusters[ci].nodes, id)
		}
	}
	if l, ok := attrs["label"]; ok && l != "" {
		n.label = l
	}
	if s, ok := attrs["shape"]; ok && s != "" {
		n.shape = s
	}
	return n
}

func (p *dotParser) parseNodeOrEdge() bool {
	t, err := p.take()
	if err != nil || t.kind == 'p' {
		return false
	}
	cur := t.text
	// Drop an optional :port suffix.
	if nt, err := p.peek(); err == nil && nt.kind == 'p' && nt.text == ":" {
		_, _ = p.take()
		if _, err := p.take(); err != nil {
			return false
		}
	}
	attrs := map[string]string{}
	if nt, err := p.peek(); err == nil && nt.kind == 'p' && nt.text == "[" {
		attrs = p.parseAttrs()
	}
	p.node(cur, attrs)
	chainStart := len(p.g.edges)
	lastExplicit := false
	for {
		nt, err := p.peek()
		if err != nil || nt.kind != 'p' || nt.text != "->" && nt.text != "--" {
			break
		}
		_, _ = p.take()
		directed := nt.text == "->"
		if directed != p.g.directed {
			return false
		}
		dst, err := p.take()
		if err != nil || dst.kind == 'p' {
			return false
		}
		to := dst.text
		if ct, err := p.peek(); err == nil && ct.kind == 'p' && ct.text == ":" {
			_, _ = p.take()
			_, _ = p.take()
		}
		eattrs := map[string]string{}
		for k, v := range p.defaultEdge {
			eattrs[k] = v
		}
		explicit := false
		if at, err := p.peek(); err == nil && at.kind == 'p' && at.text == "[" {
			explicit = true
			for k, v := range p.parseAttrs() {
				eattrs[k] = v
			}
		}
		lastExplicit = explicit
		p.node(to, nil)
		p.g.edges = append(p.g.edges, dotEdge{from: cur, to: to, label: eattrs["label"], directed: directed})
		cur = to
		if len(p.g.edges) > 16384 {
			return false
		}
	}
	if lastExplicit && len(p.g.edges) > chainStart {
		label := p.g.edges[len(p.g.edges)-1].label
		for i := chainStart; i < len(p.g.edges); i++ {
			p.g.edges[i].label = label
		}
	}
	return true
}

func dotEmitMermaid(g *dotGraph) string {
	ids := map[string]string{}
	for i, id := range g.order {
		ids[id] = fmt.Sprintf("n%d", i)
	}
	emitNode := func(b *strings.Builder, id string) {
		n := g.nodes[id]
		label := strings.NewReplacer(`"`, "#quot;", "\n", `\n`).Replace(n.label)
		shape := strings.ToLower(n.shape)
		switch shape {
		case "ellipse", "oval":
			fmt.Fprintf(b, "  %s([\"%s\"])\n", ids[id], label)
		case "diamond":
			fmt.Fprintf(b, "  %s{\"%s\"}\n", ids[id], label)
		case "circle":
			fmt.Fprintf(b, "  %s((\"%s\"))\n", ids[id], label)
		case "round", "rounded", "stadium":
			fmt.Fprintf(b, "  %s(\"%s\")\n", ids[id], label)
		case "hexagon":
			fmt.Fprintf(b, "  %s{{\"%s\"}}\n", ids[id], label)
		case "cylinder":
			fmt.Fprintf(b, "  %s[(\"%s\")]\n", ids[id], label)
		default:
			fmt.Fprintf(b, "  %s[\"%s\"]\n", ids[id], label)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "flowchart %s\n", g.rankdir)
	placed := map[string]bool{}
	for _, c := range g.clusters {
		name := strings.TrimSpace(c.name)
		if name == "" {
			continue
		}
		fmt.Fprintf(&b, "  subgraph %s\n", name)
		for _, id := range c.nodes {
			if !placed[id] {
				emitNode(&b, id)
				placed[id] = true
			}
		}
		b.WriteString("  end\n")
	}
	for _, id := range g.order {
		if !placed[id] {
			emitNode(&b, id)
		}
	}
	for _, e := range g.edges {
		op := "-->"
		if !e.directed {
			op = "---"
		}
		if e.label != "" {
			label := strings.NewReplacer(`"`, "#quot;", "\n", `\n`).Replace(e.label)
			fmt.Fprintf(&b, "  %s %s|\"%s\"| %s\n", ids[e.from], op, label, ids[e.to])
		} else {
			fmt.Fprintf(&b, "  %s %s %s\n", ids[e.from], op, ids[e.to])
		}
	}
	return b.String()
}

func (a *App) dotBlock(p *theme.Palette, fallback func(c *ui.Context, b *markdown.CodeBlockView)) func(c *ui.Context, b *markdown.CodeBlockView) {
	return func(c *ui.Context, b *markdown.CodeBlockView) {
		mer, ok := dotMermaidCached(b.Code())
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		d, ok := merParseCached(mer, merPalette(p))
		if !ok {
			fallbackCode(c, b, fallback)
			return
		}
		box := figureFrame(c, p)
		st := ui.Local(box, "figure-dot", func() figureState {
			return *newFigureState()
		})
		box.Children(func() {
			head := figureHeaderTagged(c, p, "Graphviz", "DOT")
			head.Children(func() {
				active := 0
				if st.source {
					active = 1
				}
				if clicked := segmented(c, p, []string{"Preview", "Source"}, active); clicked >= 0 && clicked != active {
					st.source = clicked == 1
					c.Invalidate()
				}
				if copyButton(c, p, figCopied(c, st)) {
					copyAction(c, b, st)
				}
			})
			if st.source {
				sourceBody(c, b)
				return
			}
			stage := ui.Box(c).AlignSelf(ui.Stretch).MinWidth(0).Height(300).Clip()
			stage.Children(func() {
				canvas := figureCanvas(c, p, "Graphviz diagram", 300)
				azZoomInput(canvas, &st.zoom, 0.25, 4, 0.25, true)
				if dx, dy, ok := canvas.Dragged(); ok {
					st.panX += dx
					st.panY += dy
				}
				if canvas.Pressed() {
					canvas.Cursor(ui.CursorGrabbing)
				}
				canvas.Draw(func(pt *ui.Painter, r ui.Rect) {
					fit := min((r.W-28)/d.w, (r.H-28)/d.h, float32(1))
					if fit <= 0 {
						fit = 1
					}
					s := fit * st.zoom
					pt.Transform(ui.Scaling(s, s).Then(ui.Translation(st.panX, st.panY)), r.X+r.W/2, r.Y+r.H/2, func() {
						d.draw(pt, r.X+r.W/2-d.w/2, r.Y+r.H/2-d.h/2)
					})
				})
				zoomHUD(c, p, &st.zoom, 0.25, 4, 0.25, st.zoom == 1 && st.panX == 0 && st.panY == 0, func() {
					st.panX, st.panY = 0, 0
				})
			})
		})
	}
}
