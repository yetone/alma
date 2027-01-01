package app

// Shared syntax roles and font metrics for file views.

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"github.com/yetone/alma/desktop-native/internal/theme"
)

const (
	artCodeRow    = 19.5    // LINE_HEIGHT
	artCodeSize   = 10.5625 // text-[0.8125rem] in the dock's 13px root
	artCodeGutter = 39      // min-w-[3rem]
	artCodeTab    = 8       // the browser's tab-size
)

// Roles a token plays, finer than the lexer's kinds where shiki's
// TextMate scopes color them apart.
type artRole uint8

const (
	artRText artRole = iota
	artRPunct
	artRKeyword
	artRFunction
	artRString
	artRComment
	artROperator
	artRProperty // a member, an import specifier, a JSON key
	artRDecl     // a const/let/var name
	artRObject   // a variable before a dot
	artRVariable
	artRType
	artRNumber
	artRConstant
	artRTag
	artRAttribute
	artREscape
	artRMeta
	artRHeading
	artRLink
	artRCode
	artRInserted
	artRDeleted
	artRCount
)

// artCodeLight / artCodeDark are the code colours with no base46 scheme
// picked: one-light / one-dark-pro's roles in quiet, low-chroma inks
// (sage strings, mist-blue calls, lavender keywords, sand types, dusty
// rose for tags and deletions) instead of their saturated pinks and cyans.
var artCodeLight = [artRCount]string{
	artRText: "#3a3c42", artRPunct: "#6b6e75", artRKeyword: "#7a619e", artRFunction: "#46698f",
	artRString: "#527c58", artRComment: "#9b9ea5", artROperator: "#4a7b7d", artRProperty: "#94604f",
	artRDecl: "#87693a", artRObject: "#3a3c42", artRVariable: "#3a3c42", artRType: "#87693a",
	artRNumber: "#956a45", artRConstant: "#4a7b7d", artRTag: "#985f60", artRAttribute: "#87693a",
	artREscape: "#4a7b7d", artRMeta: "#46698f", artRHeading: "#985f60", artRLink: "#46698f",
	artRCode: "#527c58", artRInserted: "#527c58", artRDeleted: "#985f60",
}

var artCodeDark = [artRCount]string{
	artRText: "#c8cad0", artRPunct: "#8d9098", artRKeyword: "#b3a6cf", artRFunction: "#9db6d1",
	artRString: "#a9c3a4", artRComment: "#6d7078", artROperator: "#9cbcbc", artRProperty: "#cbb39f",
	artRDecl: "#d3bf96", artRObject: "#d3bf96", artRVariable: "#c8cad0", artRType: "#d3bf96",
	artRNumber: "#cfa587", artRConstant: "#cfa587", artRTag: "#c99d9d", artRAttribute: "#cfa587",
	artREscape: "#9cbcbc", artRMeta: "#9db6d1", artRHeading: "#c99d9d", artRLink: "#9db6d1",
	artRCode: "#a9c3a4", artRInserted: "#a9c3a4", artRDeleted: "#c99d9d",
}

func artKindRole(k editor.TokenKind) artRole {
	switch k {
	case editor.TokenKeyword:
		return artRKeyword
	case editor.TokenType:
		return artRType
	case editor.TokenFunction:
		return artRFunction
	case editor.TokenVariable:
		return artRVariable
	case editor.TokenProperty:
		return artRProperty
	case editor.TokenConstant:
		return artRConstant
	case editor.TokenNumber:
		return artRNumber
	case editor.TokenString:
		return artRString
	case editor.TokenEscape, editor.TokenRegexp:
		return artREscape
	case editor.TokenComment:
		return artRComment
	case editor.TokenOperator:
		return artROperator
	case editor.TokenPunctuation:
		return artRPunct
	case editor.TokenTag:
		return artRTag
	case editor.TokenAttribute:
		return artRAttribute
	case editor.TokenMeta:
		return artRMeta
	case editor.TokenHeading, editor.TokenStrong:
		return artRHeading
	case editor.TokenLink:
		return artRLink
	case editor.TokenCode:
		return artRCode
	case editor.TokenInserted:
		return artRInserted
	case editor.TokenDeleted:
		return artRDeleted
	}
	return artRText
}

// artTok is a run of a line with its role.
type artTok struct {
	text string
	role artRole
}

// artTokenize splits text into lines of roled runs, tabs expanded. A nil
// language gives plain lines.
func artTokenize(lang *editor.Language, text string) [][]artTok {
	raw := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([][]artTok, len(raw))
	js := lang != nil && (lang.Name == "JavaScript" || lang.Name == "TypeScript")
	var state uint64
	var toks []editor.Token
	inImport := false
	for i, line := range raw {
		line = artExpandTabs(line)
		if lang == nil || lang.Tokenizer == nil || len(line) > 4000 {
			if line != "" {
				out[i] = []artTok{{line, artRText}}
			}
			continue
		}
		toks, state = lang.Tokenizer.Tokenize(line, state, toks[:0])
		var runs []artTok
		start := 0
		for _, t := range toks {
			end := min(t.End, len(line))
			if end <= start {
				continue
			}
			runs = append(runs, artTok{line[start:end], artKindRole(t.Kind)})
			start = end
		}
		if start < len(line) {
			runs = append(runs, artTok{line[start:], artRText})
		}
		if js {
			inImport = artJSRoles(runs, inImport)
		} else {
			artGenericRoles(runs)
		}
		out[i] = runs
	}
	return out
}

func artExpandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := artCodeTab - col%artCodeTab
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

// artNextSig is the first non-blank run after i, or -1.
func artNextSig(runs []artTok, i int) int {
	for j := i + 1; j < len(runs); j++ {
		if strings.TrimSpace(runs[j].text) != "" {
			return j
		}
	}
	return -1
}

func artPrevSig(runs []artTok, i int) int {
	for j := i - 1; j >= 0; j-- {
		if strings.TrimSpace(runs[j].text) != "" {
			return j
		}
	}
	return -1
}

// artPunctRuns colors bare punctuation (the lexer may call it operator
// or text) as shiki does.
func artPunctRun(t *artTok) {
	if s := strings.TrimSpace(t.text); s != "" && strings.Trim(s, ".,;:()[]{}") == "" && t.role != artRString && t.role != artRComment {
		t.role = artRPunct
	}
}

// artGenericRoles: a member called is a function.
func artGenericRoles(runs []artTok) {
	for i := range runs {
		t := &runs[i]
		artPunctRun(t)
		if t.role == artRProperty {
			if j := artNextSig(runs, i); j >= 0 && strings.HasPrefix(strings.TrimSpace(runs[j].text), "(") {
				t.role = artRFunction
			}
		}
	}
}

// artJSRoles gives JS/TS identifiers shiki's roles: declared names,
// import specifiers, objects before a dot, members called. It returns
// whether the line ends inside import braces.
func artJSRoles(runs []artTok, inImport bool) bool {
	importLine := false
	for i := range runs {
		t := &runs[i]
		artPunctRun(t)
		word := strings.TrimSpace(t.text)
		if t.role == artRKeyword && word == "import" {
			importLine = true
		}
		if t.role == artRPunct {
			if importLine && strings.Contains(word, "{") {
				inImport = true
			}
			if inImport && strings.Contains(word, "}") {
				inImport = false
			}
		}
		next := artNextSig(runs, i)
		nextText := ""
		if next >= 0 {
			nextText = strings.TrimSpace(runs[next].text)
		}
		switch t.role {
		case artRVariable:
			prev := artPrevSig(runs, i)
			switch {
			case inImport:
				t.role = artRProperty
			case prev >= 0 && runs[prev].role == artRKeyword && (strings.TrimSpace(runs[prev].text) == "const" || strings.TrimSpace(runs[prev].text) == "let" || strings.TrimSpace(runs[prev].text) == "var"):
				t.role = artRDecl
			case strings.HasPrefix(nextText, "("):
				t.role = artRFunction
			case strings.HasPrefix(nextText, "."):
				t.role = artRObject
			}
		case artRProperty:
			if strings.HasPrefix(nextText, "(") {
				t.role = artRFunction
			}
		case artRText:
			if word == "=" || word == "=>" || word == "+" || word == "-" {
				t.role = artROperator
			}
		}
	}
	if !importLine && !inImport {
		return false
	}
	return inImport
}

var artMonoW float32

// artMonoAdvance is the code font's advance per character.
func artMonoAdvance() float32 {
	if artMonoW == 0 {
		l := ui.ShapeText(strings.Repeat("0", 100), ui.Font{Family: theme.FontMono, Size: artCodeSize, LineHeight: 1.5}, 0)
		w, _ := l.Size()
		artMonoW = w / 100
		if artMonoW <= 0 {
			artMonoW = artCodeSize * 0.6
		}
	}
	return artMonoW
}
