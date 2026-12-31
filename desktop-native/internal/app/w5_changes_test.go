package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/yetone/alma/desktop-native/internal/api"
	"github.com/yetone/alma/desktop-native/internal/i18n"
)

func w5cPart(t *testing.T, id, tool, input, output string) api.Part {
	return rfPart(t, fmt.Sprintf(`{"type":"tool-%s","toolCallId":%q,"state":"output-available","input":%s,"output":%s}`, tool, id, input, output))
}

func w5cApp(t *testing.T, parts ...api.Part) (*App, *threadState) {
	t.Helper()
	a, ts := liveApp()
	ws := "w1"
	a.threads[0].WorkspaceID = &ws
	ts.data.Thread = a.threads[0]
	a.sb.workspaces = []api.Workspace{{ID: ws, Name: "app", Path: "/work/app"}}
	a.sb.wsAsked = true
	a.cv.ws = map[string]*cvWorkspace{ws: {loaded: true, w: &api.CVWorkspace{ID: ws, Name: "app", Path: "/work/app"}}}
	asst := mustMsg("a1", "assistant", "", 1)
	asst.Message.Parts = append(parts, rfPart(t, `{"type":"text","text":"Done.","state":"done"}`))
	ts.data.Messages = []api.Message{mustMsg("u1", "user", "Change the files", 0), asst}
	return a, ts
}

// 帅脸锋芒: after changing a project's files a reply showed cards that cut
// the names and the paths off. It lists them: whole name, folder, lines
// added and removed; a click shows the diff.
func TestChangedFilesList(t *testing.T) {
	prev := i18n.Language()
	defer i18n.SetLanguage(prev)
	const long = "useConversationComposerAttachmentUploadProgress.ts"
	var parts []api.Part
	parts = append(parts,
		w5cPart(t, "c1", "Edit", `{"file_path":"/work/app/src/features/chat/composer/`+long+`","old_string":"one\ntwo","new_string":"one\n2\n3"}`, `{"file_path":"/work/app/src/features/chat/composer/`+long+`","replacements":1,"start_line":4}`),
		// the same file, named relative to the workspace
		w5cPart(t, "c2", "Edit", `{"file_path":"src/features/chat/composer/`+long+`","old_string":"a","new_string":"b"}`, `"ok"`),
		w5cPart(t, "c3", "Write", `{"file_path":"/work/app/README.md","content":"# App\n\nHello\n"}`, `{"file_path":"/work/app/README.md"}`),
		w5cPart(t, "c4", "Edit", `{"path":"src/main.go","edits":[{"op":"replace","pos":"3#AB","lines":["x"]}]}`, `{"result":"Applied","changed":true}`),
	)
	for i := 0; i < 6; i++ {
		parts = append(parts, w5cPart(t, fmt.Sprint("d", i), "Edit", fmt.Sprintf(`{"file_path":"/work/app/src/api/part%d.ts","old_string":"x","new_string":"y"}`, i), `"ok"`))
	}
	for _, lang := range []string{"en", "zh"} {
		for _, dark := range []bool{false, true} {
			i18n.SetLanguage(lang)
			scheme := map[bool]string{false: "light", true: "dark"}[dark]
			a, _ := w5cApp(t, parts...)
			a.settingsTree = map[string]any{"general": map[string]any{"theme": scheme}}
			a.themeSetting = scheme
			tt := ui.NewTester(a.View, 1100, 820)
			tt.SetScale(2)
			tt.SetDark(dark)
			rfFrames(tt, 30)
			head := map[string]string{"en": "9 files changed", "zh": "9 个文件已更改"}[lang]
			for _, want := range []string{head, long, "src/features/chat/composer", "README.md", "main.go", "part0.ts", "src/api", "+3", "−2", "+12", "−8"} {
				if !tt.HasText(want) {
					t.Errorf("%s/%s: the list lacks %q: %q", lang, scheme, want, tt.Texts())
				}
			}
			if tt.HasText("part5.ts") {
				t.Errorf("%s: a long list is not folded", lang)
			}
			rfSave(t, tt, "changed-list-"+lang+"-"+scheme)
			if lang == "zh" {
				continue
			}
			if err := tt.Click(long); err != nil {
				t.Fatal(err)
			}
			rfFrames(tt, 10)
			if !tt.HasText("two") {
				t.Errorf("%s: the diff did not open: %q", scheme, tt.Texts())
			}
			rfSave(t, tt, "changed-list-open-"+scheme)
			if err := tt.Click(long); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("3 more"); err != nil {
				t.Fatal(err)
			}
			rfFrames(tt, 5)
			if !tt.HasText("part5.ts") {
				t.Errorf("%s: 3 more did not show the rest", scheme)
			}
			if err := tt.Click(head); err != nil {
				t.Fatal(err)
			}
			rfFrames(tt, 60)
			if tt.HasText("README.md") {
				t.Errorf("%s: the header did not fold the list", scheme)
			}
		}
	}
}

// In a narrow window the folder gives way, then the name; the counts and
// the button stay inside.
func TestChangedFilesListNarrow(t *testing.T) {
	const long = "useConversationComposerAttachmentUploadProgress.ts"
	a, _ := w5cApp(t,
		w5cPart(t, "c1", "Edit", `{"file_path":"/work/app/src/features/chat/composer/`+long+`","old_string":"one","new_string":"two"}`, `"ok"`))
	a.sidebarShown = false
	for _, w := range []int{420, 560, 900} {
		tt := ui.NewTester(a.View, w, 700)
		tt.SetScale(2)
		rfFrames(tt, 30)
		names := tt.FindAll(long) // the row, then the words in it
		if len(names) != 2 {
			t.Fatalf("%d: names at %+v: %q", w, names, tt.Texts())
		}
		n := names[1]
		all := tt.FindAll("−1") // the header's, then the file's
		if len(all) != 2 {
			t.Fatalf("%d: counts at %+v", w, all)
		}
		st := all[1]
		if n.X+n.W > st.X || st.X+st.W > float32(w) {
			t.Errorf("%d: name %+v, counts %+v", w, n, st)
		}
		rfSave(t, tt, fmt.Sprintf("changed-list-w%d", w))
	}
}

func TestW5ResSplit(t *testing.T) {
	cards := func(rs ...msgResource) string {
		c, l := w5ResSplit(rs)
		var b strings.Builder
		for _, r := range c {
			b.WriteString(r.path + " ")
		}
		b.WriteString("|")
		for _, r := range l {
			b.WriteString(" " + r.path)
		}
		return b.String()
	}
	sent := msgResource{path: "/out/report.pdf"}
	wrote := func(p string) msgResource { return msgResource{path: p, derived: true} }
	edited := func(p string) msgResource { return msgResource{path: p, derived: true, edited: true} }
	for _, c := range []struct{ got, want string }{
		{cards(sent, wrote("/w/a.go")), "/out/report.pdf | /w/a.go"},
		{cards(wrote("/w/report.md")), "/w/report.md |"},
		{cards(wrote("/w/page.html"), sent), "/w/page.html /out/report.pdf |"},
		{cards(edited("/w/README.md")), "| /w/README.md"},
		{cards(wrote("/w/a.md"), wrote("/w/b.md"), wrote("/w/c.md")), "| /w/a.md /w/b.md /w/c.md"},
		{cards(wrote("/w/a.md"), wrote("/w/a.go")), "| /w/a.md /w/a.go"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
}

// A document written and then edited, named two ways, is a changed file.
func TestW5ResListKeepsEdited(t *testing.T) {
	l := w5ResList([]msgResource{{path: "/w/a.md", derived: true}, {path: "a.md", derived: true, edited: true}}, "/w")
	if len(l) != 1 || !l[0].edited {
		t.Errorf("got %+v", l)
	}
}
