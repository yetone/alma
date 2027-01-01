package herdr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// dimSaid is a prompt and the keys each of its choices sends, a line each.
func dimSaid(p *pendingPrompt) string {
	if p == nil {
		return "none"
	}
	steps := func(ss []answerStep, why string) string {
		if why != "" {
			return "! " + why
		}
		var out []string
		for _, s := range ss {
			if s.isText {
				out = append(out, fmt.Sprintf("%q", s.text))
			} else {
				out = append(out, strings.Join(s.keys, " "))
			}
		}
		return strings.Join(out, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "? %s\n", *p.question)
	if c := p.context; c != nil {
		if c.title != "" {
			fmt.Fprintf(&b, "title %s\n", c.title)
		}
		for _, d := range c.detail {
			fmt.Fprintf(&b, "detail %s\n", d)
		}
		if c.command != nil {
			fmt.Fprintf(&b, "$ %s\n", *c.command)
		}
	}
	words := "my words"
	for i, o := range p.options {
		at, box := " ", ""
		if o.selected {
			at = ">"
		}
		if o.checked != nil {
			box = map[bool]string{true: "[x] ", false: "[ ] "}[*o.checked]
		}
		label := o.label
		if o.detail != "" {
			label += " | " + o.detail
		}
		fmt.Fprintf(&b, "%s %s %s%s => %s\n", at, o.number, box, label, steps(answerSteps(p, i+1, &words, false)))
	}
	if p.submit != nil {
		fmt.Fprintf(&b, "%s => %s\n", p.submit.label, steps(answerSteps(p, 0, nil, true)))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// The screens in testdata/dimscreens are Dim's own, recorded in English and
// in Chinese.
func TestDimPromptReadsItsBoxes(t *testing.T) {
	const outside = "$ echo out > /Users/me/dev/outside.txt && curl -sS -m 3 http://127.0.0.1:18123/v1/models"
	const file = "title Writing outside the session workspace requires approval: /Users/me/dev/outside2.txt\n" +
		`$ write {"path":"/Users/me/dev/outside2.txt","content":"x\n","env":"local"}`
	const ask = "? Which colour?\n"
	const pizza = "? Which toppings should the pizza have?\n"
	for name, want := range map[string]string{
		"en-idle": "none", "en-after": "none", "en-settings": "none",
		"zh-idle": "none", "zh-after": "none", "zh-settings": "none",
		"en-approve": "? Permission required\ntitle Write outside the folder\n" +
			"detail Tool `exec` requires approval for starting processes under the workspace-write preset\n" + outside + "\n" +
			"> 1 Allow once => enter\n  2 Reject => right enter",
		"zh-approve": "? 需要授权\ntitle Write outside the folder\n" +
			"detail Tool `exec` requires approval for starting processes under the workspace-write preset\n" + outside + "\n" +
			"> 1 允许一次 => enter\n  2 拒绝 => right enter",
		"en-approve-session": "? Permission required\n" + file + "\n" +
			"> 1 Allow once => enter\n  2 Allow for this session => right enter\n  3 Reject => right right enter",
		"zh-approve-moved": "? 需要授权\n" + file + "\n" +
			"  1 允许一次 => left enter\n> 2 本次会话内允许 => enter\n  3 拒绝 => right enter",
		"en-ask": ask + "> 1 Red | warm => 1, enter\n  2 Blue | cold => 2, enter\n  3 Type something => 3, \"my words\", enter, enter",
		"zh-ask": ask + "> 1 Red | warm => 1, enter\n  2 Blue | cold => 2, enter\n  3 Type something => 3, \"my words\", enter, enter",
		// The field for the user's words is open: a digit would go into it.
		"en-ask-typing": ask + "  1 Red | warm => esc, 1, enter\n  2 Blue | cold => esc, 2, enter\n> 3 Type something => \"my words\", enter, enter",
		"zh-ask-typing": ask + "  1 Red | warm => esc, 1, enter\n  2 Blue | cold => esc, 2, enter\n> 3 Type something => \"my words\", enter, enter",
		"en-ask-typed": ask + "  1 Red | warm => esc, 1, enter\n  2 Blue | cold => esc, 2, enter\n" +
			"> 3 green one => backspace backspace backspace backspace backspace backspace backspace backspace backspace, \"my words\", enter, enter",
		"en-ask-confirm": "? Review your answers and press Enter to submit.\ndetail Colour: green one\n> 1 Confirm => enter",
		"zh-ask-confirm": "? 确认答案后按 Enter 提交。\ndetail Colour: green one\n> 1 确认 => enter",
		"en-multi": pizza + "> 1 [ ] Cheese | melted on top => 1\n  2 [ ] Olives | black ones => 2\n  3 [ ] Basil => 3\n" +
			"  4 [ ] Type something => 4, \"my words\", enter\nNext => tab",
		"zh-multi-ticked": pizza + "  1 [x] Cheese | melted on top => 1\n  2 [ ] Olives | black ones => 2\n> 3 [x] Basil => 3\n" +
			"  4 [ ] Type something => 4, \"my words\", enter\nNext => tab",
		"en-multi-size":    "? How large?\n> 1 Small => 1, enter\n  2 Large => 2, enter\n  3 Type something => 3, \"my words\", enter, enter",
		"en-multi-confirm": "? Review your answers and press Enter to submit.\ndetail Toppings: Cheese, Basil\ndetail Size: Large\n> 1 Confirm => enter",
	} {
		b, err := os.ReadFile("testdata/dimscreens/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		if got := dimSaid(parsePrompt(string(b))); got != want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, want)
		}
	}
}

// What the recorded screens don't show: a narrow pane, a subagent's request,
// a question of boxes alone, and things that only look like a box of Dim's.
func TestDimPromptShapes(t *testing.T) {
	box := func(title, foot string, rows ...string) string {
		return " words\n ╭─" + title + "──╮\n │ " + strings.Join(rows, " │\n │ ") + " │\n ╰──" + foot + "─╯\n ⏵⏵ Full access\n"
	}
	keys := " ↑↓ move · Tab/←→ switch · Esc decline "
	shapes := map[string]struct{ screen, want string }{
		"one question of three, narrow": {box("", keys, "›   Size 2/3", "", "How large?", "› 1 ( ) Small · a slice", "  2 ( ) Large"),
			"? How large?\n> 1 Small · a slice => 1\n  2 Large => 2"},
		"the only question, narrow": {box("", keys, "› ✓ Size 1/2", "", "How large", "is it?", "  1 ( ) Small", "› 2 (•) Large"),
			"? How large is it?\n  1 Small => 1, enter\n> 2 Large => 2, enter"},
		"no room for the count": {box("", keys, "› ✓ Size     Confirm", "", "How large?", "  1 ( ) Small", "› 2 (•) Large"),
			"? How large?\n  1 Small => 1, enter\n> 2 Large => 2, enter"},
		"boxes alone": {box("", keys, "›   Tests     Confirm     1/2", "", "Which?", "› 1 [ ] Unit", "  2 [x] End to end"),
			"? Which?\n> 1 [ ] Unit => 1\n  2 [x] End to end => 2\nSubmit => tab, enter"},
		"a subagent's request": {box(" Subagent tool approval [local] ", "", "Leader branch: root", "exec: rm -r build", "", "› Allow once     Reject"),
			"? Subagent tool approval\ntitle Leader branch: root\ndetail exec: rm -r build\n> 1 Allow once => enter\n  2 Reject => right enter"},
		"words in Dim's own field":  {box("", " 1.2K / 128K ", "› one     two     three"), "none"},
		"a titled box with columns": {box(" Files ", "", "› name     size"), "none"},
		"a box further up":          {box(" Permission required ", "", "# x", "› Allow once     Reject     Permissions") + strings.Repeat("more\n", 6), "none"},
	}
	for name, c := range shapes {
		if got := dimSaid(parsePrompt(c.screen)); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.want)
		}
	}
	screens := map[string]string{}
	for name, c := range shapes {
		screens[name] = c.screen
	}
	dimSharedList(t, screens)
	p := parsePrompt(box("", keys, "›   Size     Confirm   1/2", "", "How large?", "› 1 ( ) Small", "  2 ( ) Type your own answer"))
	if _, why := answerSteps(p, 2, nil, false); !strings.Contains(why, "--text") {
		t.Errorf("words missing: %q", why)
	}
}

type dimWant struct {
	Name   string      `json:"name"`
	Screen string      `json:"screen,omitempty"` // none: the recorded <name>.txt
	Want   *dimWantAsk `json:"want"`
}

type dimWantAsk struct {
	Question string          `json:"question"`
	Title    string          `json:"title,omitempty"`
	Detail   []string        `json:"detail,omitempty"`
	Command  string          `json:"command,omitempty"`
	Options  []dimWantOption `json:"options"`
	Submit   string          `json:"submit,omitempty"`
	Keys     [][]string      `json:"submitKeys,omitempty"`
}

type dimWantOption struct {
	Number   string     `json:"number"`
	Label    string     `json:"label"`
	Detail   string     `json:"detail,omitempty"`
	Selected bool       `json:"selected,omitempty"`
	Checked  *bool      `json:"checked,omitempty"`
	Keys     [][]string `json:"keys,omitempty"`
	Erase    int        `json:"erase,omitempty"`
	Done     [][]string `json:"done,omitempty"` // after the user's words
}

// dimSharedList checks testdata/dimscreens/want.json, which the desktop app,
// iOS and Android read the same screens against. DIM_UPDATE_WANT=1 writes it
// from what this package reads, which the tests above hold to.
func dimSharedList(t *testing.T, shapes map[string]string) {
	const file = "testdata/dimscreens/want.json"
	files, _ := filepath.Glob("testdata/dimscreens/*.txt")
	var list []dimWant
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		w := dimWant{Name: strings.TrimSuffix(filepath.Base(f), ".txt"), Want: dimWanted(parsePrompt(string(b)))}
		if w.Want != nil && (InputBoxShows(string(b)) || !DialogShows(string(b))) {
			t.Errorf("%s: input box %v, dialog %v", w.Name, InputBoxShows(string(b)), DialogShows(string(b)))
		}
		list = append(list, w)
	}
	names := make([]string, 0, len(shapes))
	for name := range shapes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		list = append(list, dimWant{Name: name, Screen: shapes[name], Want: dimWanted(parsePrompt(shapes[name]))})
	}
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(list); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DIM_UPDATE_WANT") != "" {
		if err := os.WriteFile(file, b.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if old, _ := os.ReadFile(file); !bytes.Equal(old, b.Bytes()) {
		t.Error(file + " is not what parsePrompt reads; DIM_UPDATE_WANT=1 writes it")
	}
}

func dimWanted(p *pendingPrompt) *dimWantAsk {
	if p == nil {
		return nil
	}
	w := &dimWantAsk{Question: *p.question}
	if c := p.context; c != nil {
		w.Title, w.Detail = c.title, c.detail
		if c.command != nil {
			w.Command = *c.command
		}
	}
	for _, o := range p.options {
		x := dimWantOption{Number: o.number, Label: o.label, Detail: o.detail, Selected: o.selected, Checked: o.checked, Keys: o.keys}
		if o.write != nil {
			x.Erase, x.Done = o.write.erase, o.write.done
		}
		w.Options = append(w.Options, x)
	}
	if p.submit != nil {
		w.Submit, w.Keys = p.submit.label, p.submit.keys
	}
	return w
}
