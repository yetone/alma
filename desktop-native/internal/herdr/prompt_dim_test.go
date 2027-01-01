package herdr

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// Dim's recorded screens, and what the server reads off them
// (server-go/internal/herdr/dimprompt_test.go): the app reads the same.
func TestDimPromptAsTheServer(t *testing.T) {
	const dir = "../../../server-go/internal/herdr/testdata/dimscreens/"
	type option struct {
		Number, Label, Detail string
		Selected              bool
		Checked               *bool
		Keys, Done            [][]string
		Erase                 int
	}
	var list []struct {
		Name, Screen string
		Want         *struct {
			Question, Title, Command, Submit string
			Detail                           []string
			Options                          []option
			SubmitKeys                       [][]string
		}
	}
	b, err := os.ReadFile(dir + "want.json")
	if err == nil {
		err = json.Unmarshal(b, &list)
	}
	if err != nil || len(list) < 30 {
		t.Fatal(err, len(list))
	}
	for _, c := range list {
		if c.Screen == "" {
			b, err := os.ReadFile(dir + c.Name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			c.Screen = string(b)
		}
		p := ParsePrompt(c.Screen)
		if (p == nil) != (c.Want == nil) || c.Want != nil && !ScreenDialog(c.Screen) {
			t.Errorf("%s: read %v, dialog %v, want %v", c.Name, p != nil, ScreenDialog(c.Screen), c.Want != nil)
			continue
		}
		if p == nil {
			continue
		}
		if InputBoxShows(c.Screen) {
			t.Errorf("%s: a dialog, read as the input box", c.Name)
		}
		w := c.Want
		if *p.Question != w.Question {
			t.Errorf("%s: question %q, want %q", c.Name, *p.Question, w.Question)
		}
		ctx := PromptContext{}
		if p.Context != nil {
			ctx = *p.Context
		}
		command := ""
		if ctx.Command != nil {
			command = *ctx.Command
		}
		if ctx.Title != w.Title || command != w.Command || !reflect.DeepEqual(ctx.Detail, w.Detail) {
			t.Errorf("%s: context %+v %q, want %+v", c.Name, ctx, command, w)
		}
		cursor := -1
		var got []option
		for i, o := range p.Options {
			x := option{Number: o.Number, Label: o.Label, Detail: o.Detail, Selected: o.Selected, Checked: o.Checked, Keys: o.Keys}
			if o.Write != nil {
				x.Erase, x.Done = o.Write.Erase, o.Write.Done
			}
			if (o.Write != nil) != p.IsFreeText(i) {
				t.Errorf("%s: %s takes words: %v", c.Name, o.Label, p.IsFreeText(i))
			}
			if o.Selected {
				cursor = i
			}
			got = append(got, x)
		}
		if !reflect.DeepEqual(got, w.Options) {
			t.Errorf("%s: choices\n%+v\nwant\n%+v", c.Name, got, w.Options)
		}
		submit := ""
		if p.Submit != nil {
			submit = p.Submit.Label
		}
		if submit != w.Submit || !reflect.DeepEqual(p.SubmitKeys, w.SubmitKeys) || p.Cursor != cursor {
			t.Errorf("%s: submit %q %v, cursor %d; want %q %v, %d", c.Name, submit, p.SubmitKeys, p.Cursor, w.Submit, w.SubmitKeys, cursor)
		}
	}
}
