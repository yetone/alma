package sysclip

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Files on the clipboard, for Remote Screen between two computers: a file
// copied in Finder, Explorer or Files, and the same put there.

// Look is what the clipboard holds. Files are looked for only when the
// platform can't say cheaply that they are the same: Checked tells whether
// they were.
type Look struct {
	Text    string
	Files   []string
	Checked bool
}

// macBoard is the pasteboard macOS files go through (a test names its own).
var macBoard = "$.NSPasteboard.generalPasteboard"

const (
	// macReadFiles: Finder copies references (file:///.file/id=…), which
	// filePathURL turns into paths.
	macReadFiles = `ObjC.import('AppKit');
const out = [], items = BOARD.pasteboardItems;
if (!items.isNil()) for (let i = 0; i < items.count; i++) {
  const s = items.objectAtIndex(i).stringForType('public.file-url');
  if (s.isNil()) continue;
  const u = $.NSURL.URLWithString(s);
  if (!u.isNil() && !u.filePathURL.isNil()) out.push(ObjC.unwrap(u.filePathURL.path));
}
JSON.stringify(out)`
	macWriteFiles = `ObjC.import('AppKit');
function run(argv) {
  const board = BOARD, urls = $.NSMutableArray.array;
  for (const p of argv) urls.addObject($.NSURL.fileURLWithPath(p));
  board.clearContents;
  if (!board.writeObjects(urls)) throw new Error('the pasteboard refused the files');
}`
	// winLook writes the text, a NUL, then a path a line, from one process.
	winLook = `[Console]::OutputEncoding=[Text.Encoding]::UTF8; $t=Get-Clipboard -Raw; if ($t) { [Console]::Out.Write($t) }; ` +
		`[Console]::Out.Write([char]0); Get-Clipboard -Format FileDropList | ForEach-Object { [Console]::Out.Write($_.FullName + [char]10) }`
	winWriteFiles = `[Console]::InputEncoding=[Text.Encoding]::UTF8; ` +
		`$p=@([Console]::In.ReadToEnd().Split([char]10) | Where-Object { $_ }); Set-Clipboard -LiteralPath $p`
)

func macScript(s string) string { return strings.ReplaceAll(s, "BOARD", macBoard) }

func (c *Clipboard) goos() string {
	if c.GOOS != "" {
		return c.GOOS
	}
	return runtime.GOOS
}

func (c *Clipboard) wayland() bool {
	getenv := c.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	return getenv("WAYLAND_DISPLAY") != ""
}

// Look reads the text and the files copied. last is the text of the look
// before (nil: none): on a Mac the files' names are its text too, so the
// files are asked for, through a slower process, only when it changed.
func (c *Clipboard) Look(ctx context.Context, last *string) (Look, bool) {
	if c.goos() == "windows" {
		out, err := c.run(ctx, []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", winLook}, nil)
		if err != nil {
			return Look{}, false
		}
		text, files, _ := strings.Cut(out, "\x00")
		return Look{Text: text, Files: pathLines(files, "\n"), Checked: true}, true
	}
	text, ok := c.Read(ctx)
	if c.goos() == "darwin" {
		if !ok || last != nil && *last == text {
			return Look{Text: text}, ok
		}
		out, err := c.run(ctx, []string{"osascript", "-l", "JavaScript", "-e", macScript(macReadFiles)}, nil)
		if err != nil {
			return Look{Text: text}, true
		}
		var files []string
		_ = json.Unmarshal([]byte(strings.TrimSpace(out)), &files)
		return Look{Text: text, Files: files, Checked: true}, true
	}
	argv := []string{"xclip", "-selection", "clipboard", "-o", "-t", "text/uri-list"}
	if c.wayland() {
		argv = []string{"wl-paste", "--no-newline", "--type", "text/uri-list"}
	}
	out, err := c.run(ctx, argv, nil)
	if err != nil { // no such type: no files
		return Look{Text: text, Checked: ok}, ok
	}
	return Look{Text: text, Files: uriPaths(out), Checked: true}, true
}

// WriteFiles puts the files on the clipboard, to be pasted as files.
func (c *Clipboard) WriteFiles(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return errors.New("no files")
	}
	switch c.goos() {
	case "darwin":
		_, err := c.run(ctx, append([]string{"osascript", "-l", "JavaScript", "-e", macScript(macWriteFiles)}, paths...), nil)
		return err
	case "windows":
		in := strings.Join(paths, "\n") + "\n"
		_, err := c.run(ctx, []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", winWriteFiles}, &in)
		return err
	}
	uris := make([]string, len(paths))
	for i, p := range paths {
		uris[i] = (&url.URL{Scheme: "file", Path: p}).String()
	}
	in := strings.Join(uris, "\r\n") + "\r\n"
	argv := []string{"xclip", "-selection", "clipboard", "-i", "-t", "text/uri-list"}
	if c.wayland() {
		argv = []string{"wl-copy", "--type", "text/uri-list"}
	}
	_, err := c.run(ctx, argv, &in)
	return err
}

func pathLines(s, sep string) []string {
	var out []string
	for _, l := range strings.Split(s, sep) {
		if l = strings.TrimSuffix(l, "\r"); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// uriPaths is a text/uri-list's local files.
func uriPaths(s string) []string {
	var out []string
	for _, l := range pathLines(s, "\n") {
		u, err := url.Parse(strings.TrimSpace(l))
		if err != nil || u.Scheme != "file" || u.Host != "" && u.Host != "localhost" || !filepath.IsAbs(u.Path) {
			continue
		}
		out = append(out, u.Path)
	}
	return out
}
