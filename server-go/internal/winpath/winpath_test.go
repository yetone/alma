package winpath

import (
	"reflect"
	"testing"
)

func TestWiden(t *testing.T) {
	const old, codex = `C:\Windows`, `C:\Users\me\AppData\Local\Programs\OpenAI\Codex\bin`
	for _, c := range []struct{ name, cur, now, want string }{
		{"nothing read", old, "", old},
		{"the same", old, `c:\windows\`, old},
		{"one more, once, behind", old, codex + ";" + old + ";" + codex + `\;`, old + ";" + codex},
		{"no PATH of its own", "", old + ";" + codex, old + ";" + codex},
	} {
		if got := Widen(c.cur, c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	env := []string{"A=1", "Path=" + old, "B=2"}
	if got := WidenEnv(env, codex); !reflect.DeepEqual(got, []string{"A=1", "Path=" + old + ";" + codex, "B=2"}) || env[1] != "Path="+old {
		t.Error(got, env)
	}
	if got := WidenEnv([]string{"A=1"}, codex); !reflect.DeepEqual(got, []string{"A=1"}) {
		t.Error(got)
	}
}

// A PATH without Windows' own folders gets them, behind what it has; one
// that has them stays as it is (GitHub: alma-releases#1159, #1182, #1183).
func TestWithTools(t *testing.T) {
	const sys = `C:\Windows\System32`
	all := sys + `;C:\Windows;` + sys + `\Wbem;` + sys + `\WindowsPowerShell\v1.0;` + sys + `\OpenSSH`
	for _, c := range []struct{ name, in, want string }{
		{"none of them", `Path=C:\Tools`, `Path=C:\Tools;` + all},
		{"unread names", `Path=%SystemRoot%\system32;C:\Tools`, `Path=%SystemRoot%\system32;C:\Tools;` + all},
		{"all of them", `PATH=c:\windows\system32\;C:\WINDOWS;` + sys + `\Wbem\;` + sys + `\WindowsPowerShell\v1.0\;` + sys + `\OpenSSH\;C:\Tools`, ""},
		{"no PATH", `HOME=C:\Users\u`, `Path=` + all},
	} {
		want := c.want
		if want == "" {
			want = c.in
		}
		got := withTools([]string{"A=1", c.in}, `C:\Windows\`)
		if last := got[len(got)-1]; last != want || got[0] != "A=1" {
			t.Errorf("%s: %q, want %q", c.name, last, want)
		}
	}
	env := []string{`Path=C:\Tools`}
	if got := withTools(env, ""); len(got) != 1 || got[0] != env[0] {
		t.Errorf("no Windows folder: %q", got)
	}
}
