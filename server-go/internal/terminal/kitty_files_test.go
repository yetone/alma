package terminal

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeKittyReader(raw []byte) kittyFileReader {
	return func(Spec, string, int64, int64, bool) ([]byte, error) { return raw, nil }
}

func failingKittyReader() kittyFileReader {
	return func(Spec, string, int64, int64, bool) ([]byte, error) { return nil, os.ErrPermission }
}

func TestKittyFileBecomesDirect(t *testing.T) {
	pix := []byte{0, 0, 255, 255, 255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255}
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader(pix)}
	path := base64.StdEncoding.EncodeToString([]byte("/tmp/duck.png"))
	command := "\x1b_Ga=t,f=32,s=2,v=2,S=16,O=0,t=f,i=7;" + path + "\x1b\\"
	got := r.rewrite("before " + command + " after")
	want := "before \x1b_Ga=t,f=32,s=2,v=2,i=7,t=d;" +
		base64.StdEncoding.EncodeToString(pix) + "\x1b\\ after"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A Kitty file command can cross a PTY read while its terminator is in the
// next one; the clients still see one complete command.
func TestKittyFileAcrossReads(t *testing.T) {
	raw := []byte{1, 2, 3, 4}
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader(raw)}
	command := "\x1b_Ga=q,f=32,s=1,v=1,t=f,i=31;" + base64.StdEncoding.EncodeToString([]byte("x.png")) + "\x1b\\"
	first := r.rewrite(command[:len(command)-1])
	second := r.rewrite(command[len(command)-1:])
	if got := first + second; got != "\x1b_Gi=31;OK\x1b\\" {
		t.Fatalf("got %q", got)
	}
	if r.pending != nil || r.apc {
		t.Fatalf("the APC stayed pending: %q, %v", r.pending, r.apc)
	}
}

func TestKittyFileReadFailureIsOneAnswer(t *testing.T) {
	r := &kittyFileRewriter{local: true, readFile: failingKittyReader()}
	for _, media := range []string{"f", "t"} {
		r.pending, r.apc = nil, false
		command := "\x1b_Ga=t,f=100,t=" + media + ",i=42;" + base64.StdEncoding.EncodeToString([]byte("nope")) + "\x1b\\"
		if got := r.rewrite(command); got != "\x1b_Gi=42;EBADF:Failed to read image file\x1b\\" {
			t.Errorf("%s: got %q", media, got)
		}
	}
}

// A remote PTY's file names are its own: Alma neither reads nor answers for
// them, and its VT's existing unsupported answer still applies.
func TestKittyFileRemotePassesThrough(t *testing.T) {
	r := newKittyFileRewriter(Spec{Cwd: "/tmp"}, true)
	command := "\x1b_Ga=t,f=100,t=f,i=7;" + base64.StdEncoding.EncodeToString([]byte("/tmp/x.png")) + "\x1b\\"
	if got := r.rewrite(command); got != command {
		t.Fatalf("got %q, want the command unchanged", got)
	}
}

func TestKittyNonFilePassesThrough(t *testing.T) {
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader([]byte("pixels"))}
	command := "\x1b_Ga=t,f=32,s=1,v=1;AAAA\x1b\\"
	if got := r.rewrite(command); got != command {
		t.Fatalf("got %q", got)
	}
}

func TestKittyQuietFilesDoNotAnswer(t *testing.T) {
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader([]byte("png"))}
	command := "\x1b_Ga=q,f=100,t=f,i=31,q=2;" + base64.StdEncoding.EncodeToString([]byte("x.png")) + "\x1b\\"
	if got := r.rewrite(command); got != "" {
		t.Fatalf("got %q, want no reply", got)
	}
}

// An escape split across PTY reads still opens an APC, and CAN or another
// escape leaves it before a later terminator can swallow output.
func TestKittyFileParserFollowsTheVT(t *testing.T) {
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader([]byte("png"))}
	if got := r.rewrite("\x1b"); got != "" {
		t.Fatalf("lone ESC: %q", got)
	}
	command := "\x1b_Ga=t,f=100,t=f,i=7;" + base64.StdEncoding.EncodeToString([]byte("x.png")) + "\x1b\\"
	if got := r.rewrite(command); got == "" {
		t.Fatal("ESC split before APC did not open")
	}

	r.pending, r.apc, r.apcEsc = nil, false, false
	before := "\x1b_Ga=t,f=100,t=f;i=7;x"
	if got := r.rewrite(before + "\x18tail"); got != before+"\x18tail" {
		t.Fatalf("CAN: %q", got)
	}

	r.pending, r.apc, r.apcEsc = nil, false, false
	before = "\x1b_Ga=t,f=100,t=f;i=7;x"
	escape := "\x1b[G"
	if got := r.rewrite(before + escape + "tail"); got != before+escape+"tail" {
		t.Fatalf("escape: %q", got)
	}

	if got := r.rewrite("\x1b\x1bGtail"); got != "\x1b\x1bGtail" {
		t.Fatalf("consecutive escapes: %q", got)
	}
}

// An unterminated APC cannot leave the client's VT in the string forever.
func TestKittyOversizedAPCIsCancelled(t *testing.T) {
	r := &kittyFileRewriter{local: true, readFile: fakeKittyReader([]byte("png"))}
	got := r.rewrite("\x1b_Ga=t,t=f;" + strings.Repeat("x", kittyAPCMax))
	if !strings.Contains(got, "\x18") || r.pending != nil || r.apc {
		t.Fatalf("oversized APC was not cancelled: pending %q, apc %v", r.pending, r.apc)
	}
}

// A named link resolves to its target's basename, not the link's basename.
func TestKittySymlinkUsesTargetName(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	target := filepath.Join(other, "target.png")
	if err := os.WriteFile(target, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.png")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if raw, err := readKittyImageFile(Spec{Cwd: root}, link, 0, 0, false); err != nil || string(raw) != "png" {
		t.Fatalf("target: %q, %v", raw, err)
	}
}

// Alma's VT only keeps 1 MiB of one APC, so rewritten payloads are split the
// way Kitty asks before they reach it.
func TestKittyDirectChunksLargePictures(t *testing.T) {
	raw := make([]byte, 800_000)
	got := kittyDirectChunks("a=t,f=32,s=200,v=1000,i=7", map[string]string{
		"a": "t", "f": "32", "s": "200", "v": "1000", "i": "7",
	}, raw)
	parts := strings.SplitAfter(got, "\x1b\\")
	parts = parts[:len(parts)-1]
	if len(parts) != 2 {
		t.Fatalf("got %d chunks, want 2", len(parts))
	}
	for i, part := range parts {
		if len(part) >= kittyAPCMax {
			t.Fatalf("chunk %d is %d bytes", i, len(part))
		}
	}
	if !strings.Contains(parts[0], ",m=1;") || !strings.Contains(parts[1], "\x1b_Gm=0;") {
		t.Fatalf("chunk markers: %q / %q", parts[0], parts[1])
	}
}

func TestReadKittyImageFileRules(t *testing.T) {
	root := t.TempDir()
	normal := filepath.Join(root, "duck.png")
	if err := os.WriteFile(normal, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readKittyImageFile(Spec{Cwd: root}, "duck.png", 0, 0, false); err != nil || string(raw) != "png" {
		t.Fatalf("relative: %q, %v", raw, err)
	}
	if raw, err := readKittyImageFile(Spec{Cwd: root}, "duck.png", 2, 1, false); err != nil || string(raw) != "ng" {
		t.Fatalf("slice: %q, %v", raw, err)
	}
	if _, err := readKittyImageFile(Spec{Cwd: root}, "/proc/self/environ", 0, 0, false); err == nil {
		t.Fatal("read a sensitive file")
	}
	if err := os.Symlink("/proc/self/environ", filepath.Join(root, "sensitive.png")); err != nil {
		t.Fatal(err)
	}
	if _, err := readKittyImageFile(Spec{Cwd: root}, "sensitive.png", 0, 0, false); err == nil {
		t.Fatal("read a sensitive file through a symlink")
	}
	remote := filepath.Join(root, "remote-tty-graphics-protocol.png")
	if err := os.WriteFile(remote, []byte("remote"), 0o600); err != nil {
		t.Fatal(err)
	}
	otherTemp := t.TempDir()
	t.Setenv("TMPDIR", otherTemp)
	if _, err := readKittyImageFile(Spec{Cwd: root, Env: []string{"TMPDIR=" + otherTemp}}, remote, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remote); err != nil {
		t.Fatal("deleted a temporary file outside the terminal's TMPDIR")
	}

	temp := filepath.Join(t.TempDir(), "kitty-tty-graphics-protocol.png")
	if err := os.WriteFile(temp, []byte("temp"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"TMPDIR=" + filepath.Dir(temp)}
	if _, err := readKittyImageFile(Spec{Cwd: root, Env: env}, temp, 0, 0, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(temp); !os.IsNotExist(err) {
		t.Fatalf("temporary file stayed: %v", err)
	}
}

func TestSensitiveKittyPaths(t *testing.T) {
	for _, path := range []string{"/proc/1/environ", "/sys/devices", "/dev/null", `\\.\PhysicalDrive0`, `\\??\C:\x`, "NUL"} {
		if !sensitiveKittyPath(path) {
			t.Errorf("%q was allowed", path)
		}
	}
	for _, path := range []string{"/tmp/image.png", "/private/tmp/image.png", `/Users/me/image.png`, `\\?\C:\Users\me\image.png`} {
		if sensitiveKittyPath(path) {
			t.Errorf("%q was refused", path)
		}
	}
}

func TestKittyDirectKeepsUsefulKeys(t *testing.T) {
	raw := []byte{1, 2, 3, 4}
	keys := map[string]string{"a": "t", "f": "32", "s": "1", "v": "1", "i": "7", "q": "2", "t": "f", "S": "4", "O": "0"}
	got := kittyDirectChunks("a=t,f=32,s=1,v=1,i=7,q=2,t=f,S=4,O=0", keys, raw)
	if !strings.HasPrefix(got, "\x1b_Ga=t,f=32,s=1,v=1,i=7,q=2,t=d;") || !strings.HasSuffix(got, "\x1b\\") {
		t.Fatalf("got %q", got)
	}
}

// Keep file transmission from accepting a picture Alma's VT would refuse.
func TestKittyRejectsMoreThanVTPixels(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := encoded.Bytes()
	binary.BigEndian.PutUint32(data[16:], kittyImageMaxPixels+1)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	if err := kittyRawError(map[string]string{"f": "100"}, data); err != errKittyPNG {
		t.Fatalf("oversized PNG: %v", err)
	}

	// A valid header is not enough: the VT's full decode catches truncation.
	if err := kittyRawError(map[string]string{"f": "100"}, data[:len(data)-12]); err != errKittyPNG {
		t.Fatalf("truncated PNG: %v", err)
	}
	if err := kittyRawError(map[string]string{"f": "32", "s": "1", "v": "1"}, []byte{1, 2, 3, 4, 5, 6, 7, 8}); err != nil {
		t.Fatalf("raw tail bytes: %v", err)
	}
}
