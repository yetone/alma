package usershell

import "testing"

func TestPick(t *testing.T) {
	has := func(files ...string) func(string) bool {
		return func(f string) bool {
			for _, x := range files {
				if x == f {
					return true
				}
			}
			return false
		}
	}
	for _, c := range []struct {
		name, env, goos, account string
		runs                     func(string) bool
		want                     string
	}{
		{"its own", "/usr/bin/fish", "linux", "/bin/bash", has("/usr/bin/fish", "/bin/bash"), "/usr/bin/fish"},
		{"sh is a choice too", "/bin/sh", "linux", "/bin/bash", has("/bin/sh", "/bin/bash"), "/bin/sh"},
		{"none: the account's", "", "linux", "/usr/bin/zsh", has("/usr/bin/zsh", "/bin/bash"), "/usr/bin/zsh"},
		{"a bare name", "bash", "linux", "/usr/bin/zsh", has("/usr/bin/zsh", "/bin/bash"), "/usr/bin/zsh"},
		{"one that is gone", "/usr/bin/fish", "linux", "/bin/bash", has("/bin/bash"), "/bin/bash"},
		{"a service's account", "/usr/sbin/nologin", "linux", "/bin/false", has("/usr/sbin/nologin", "/bin/false", "/bin/bash"), "/bin/bash"},
		{"no account, no bash", "", "linux", "", has("/bin/sh"), "/bin/sh"},
		{"bash elsewhere", "", "linux", "", has("/usr/local/bin/bash"), "/usr/local/bin/bash"},
		{"macOS", "", "darwin", "", has("/bin/zsh", "/bin/bash"), "/bin/zsh"},
	} {
		if got := pick(c.env, c.goos, func() string { return c.account }, c.runs); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPasswdShell(t *testing.T) {
	const passwd = "root:x:0:0:root:/root:/bin/sh\nme:x:1000:1000:Me,,,:/home/me:/usr/bin/fish\nodd:x:1001:1001::/home/odd:\n"
	for uid, want := range map[string]string{"0": "/bin/sh", "1000": "/usr/bin/fish", "1001": "", "7": ""} {
		if got := passwdShell(passwd, uid); got != want {
			t.Errorf("uid %s: %q, want %q", uid, got, want)
		}
	}
}
