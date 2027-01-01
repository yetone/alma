package terminal

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// kittyFileMax is the raw file size a terminal may hand to the VT. It
// matches desktop-native's vtImageMaxData before base64 encoding.
const kittyFileMax = 64 << 20

// kittyImageMaxPixels is desktop-native's one-image limit.
const kittyImageMaxPixels = 1 << 24

// kittyAPCMax is desktop-native's VT's APC buffer. Kitty recommends 4096
// encoded-byte chunks, but a rewritten payload stays under this hard limit.
const kittyAPCMax = 1 << 20

// kittyChunkBytes is one rewritten command's encoded payload: room for its
// control and terminator, rounded down to a whole base64 quantum.
const kittyChunkBytes = (1<<20 - 128) &^ 3

// kittyError is an error whose text is the Kitty graphics answer's message.
type kittyError string

func (e kittyError) Error() string { return string(e) }

const (
	errKittyBase64  = kittyError("EINVAL:bad base64")
	errKittyParam   = kittyError("EINVAL:bad parameter")
	errKittyZlib    = kittyError("EINVAL:bad zlib")
	errKittyPNG     = kittyError("EBADPNG:cannot decode")
	errKittyPicture = kittyError("ENODATA:size and data do not match")
)

// kittyFileReader reads the media one Kitty file command names. injected
// keeps the rewriter's parser tests off the filesystem.
type kittyFileReader func(spec Spec, path string, size, offset int64, temporary bool) ([]byte, error)

// kittyFileRewriter is a session's PTY-output tap. It turns a local Kitty
// graphics file transmission into the direct payload Alma's VT already
// shows; remote sessions pass through, because the named file is theirs.
type kittyFileRewriter struct {
	local    bool
	spec     Spec
	readFile kittyFileReader

	pending []byte
	apc     bool
	apcEsc  bool
	esc     bool // a ground ESC held for its next byte
}

func newKittyFileRewriter(spec Spec, remote bool) *kittyFileRewriter {
	return &kittyFileRewriter{local: !remote, spec: spec, readFile: readKittyImageFile}
}

// rewrite feeds one decoded PTY read and returns what the clients see.
// Escape strings are stateful across reads, exactly as the PTY can cut them.
func (r *kittyFileRewriter) rewrite(data string) string {
	if r == nil || !r.local {
		return data
	}
	var out strings.Builder
	out.Grow(len(data))
	for i := 0; i < len(data); {
		c := data[i]
		i++
		if r.apc {
			r.pending = append(r.pending, c)
			if r.apcEsc {
				r.apcEsc = false
				if c == '\\' {
					out.WriteString(r.complete(string(r.pending)))
					r.pending, r.apc, r.apcEsc = nil, false, false
					continue
				}
				// Any other escape leaves the APC, exactly as the VT does.
				// Keep the ESC for the sequence that follows, without
				// re-entering the APC from its own trailing byte.
				out.Write(r.pending)
				r.pending, r.apc, r.apcEsc = nil, false, false
				continue
			}
			if c == 0x18 || c == 0x1a {
				// CAN and SUB are already in pending; emit them and keep the
				// rest out of the aborted APC.
				out.WriteString(string(r.pending))
				r.pending, r.apc, r.apcEsc = nil, false, false
				continue
			}
			r.apcEsc = c == '\x1b'
			if len(r.pending) >= kittyAPCMax {
				// Never hold a client hostage over an unterminated string.
				out.WriteString(string(r.pending))
				out.WriteByte(0x18)
				r.pending, r.apc, r.apcEsc = nil, false, false
			}
			continue
		}
		if r.esc {
			r.esc = false
			if c == '_' {
				r.pending = append([]byte(nil), '\x1b', '_')
				r.apc = true
				continue
			}
			if c == '\x1b' {
				out.WriteByte('\x1b')
				r.esc = true
				continue
			}
			r.esc = false
			out.WriteByte('\x1b')
			out.WriteByte(c)
			continue
		}
		if c == '\x1b' {
			r.esc = true
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// complete rewrites one complete APC, or returns it unchanged.
func (r *kittyFileRewriter) complete(apc string) string {
	if !strings.HasPrefix(apc, "\x1b_G") || !strings.HasSuffix(apc, "\x1b\\") {
		return apc
	}
	body := apc[2 : len(apc)-2]
	if len(body) == 0 || body[0] != 'G' {
		return apc
	}
	ctl, payload, ok := strings.Cut(body[1:], ";")
	if !ok {
		return apc
	}
	keys := map[string]string{}
	for _, kv := range strings.Split(ctl, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			keys[k] = v
		}
	}
	switch keys["a"] {
	case "q", "t":
	default:
		return apc
	}
	switch keys["t"] {
	case "f", "t":
	default:
		return apc
	}
	switch keys["m"] {
	case "", "0":
	default:
		return apc
	}
	switch keys["q"] {
	case "", "0", "1", "2":
	default:
		return apc
	}
	raw, err := r.load(payload, keys)
	if err != nil {
		var protocol kittyError
		if errors.As(err, &protocol) {
			return kittyAnswer(keys, string(protocol))
		}
		return kittyAnswer(keys, "EBADF:Failed to read image file")
	}
	if keys["a"] == "q" {
		return kittyAnswer(keys, "OK")
	}
	return kittyDirectChunks(ctl, keys, raw)
}

// load decodes and reads the file a command names. A failure opening or
// reading the file is deliberately one generic answer; malformed protocol
// data keeps its own answer.
func (r *kittyFileRewriter) load(payload string, keys map[string]string) ([]byte, error) {
	encoded, ok := kittyBase64(payload)
	if !ok {
		return nil, errKittyBase64
	}
	size, err := kittyNumber(keys, "S")
	if err != nil {
		return nil, err
	}
	offset, err := kittyNumber(keys, "O")
	if err != nil {
		return nil, err
	}
	raw, err := r.readFile(r.spec, string(encoded), size, offset, keys["t"] == "t")
	if err != nil {
		return nil, err
	}
	if len(raw) > kittyFileMax {
		return nil, errKittyPicture
	}
	if err := kittyRawError(keys, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// kittyDirectChunks repeats the control, naming the same picture as direct
// data in Kitty's chunks. File-only keys are gone; Kitty's ordering is kept.
func kittyDirectChunks(ctl string, keys map[string]string, raw []byte) string {
	parts := make([]string, 0, len(keys)+1)
	for _, kv := range strings.Split(ctl, ",") {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "t", "S", "O", "m":
			continue
		}
		parts = append(parts, kv)
	}
	parts = append(parts, "t=d")
	ctl = strings.Join(parts, ",")
	encoded := base64.StdEncoding.EncodeToString(raw)
	if len(encoded) <= kittyChunkBytes {
		return "\x1b_G" + ctl + ";" + encoded + "\x1b\\"
	}
	var b strings.Builder
	b.WriteString("\x1b_G" + ctl + ",m=1;" + encoded[:kittyChunkBytes] + "\x1b\\")
	for at := kittyChunkBytes; at < len(encoded); {
		end := min(at+kittyChunkBytes, len(encoded))
		more := "0"
		if end < len(encoded) {
			more = "1"
		}
		b.WriteString("\x1b_Gm=" + more + ";" + encoded[at:end] + "\x1b\\")
		at = end
	}
	return b.String()
}

func kittyBase64(s string) ([]byte, bool) {
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, true
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(s, "="))
	return raw, err == nil
}

func kittyInt(keys map[string]string, key string) int {
	n, _ := strconv.Atoi(keys[key])
	return n
}

// kittyNumber reads an absent number as 0, but not a malformed one.
func kittyNumber(keys map[string]string, key string) (int64, error) {
	raw, ok := keys[key]
	if !ok || raw == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, errKittyParam
	}
	return n, nil
}

// kittyAnswer is a terminal's reply to a command that named an id, with the
// protocol's quiet keys applied.
func kittyAnswer(keys map[string]string, msg string) string {
	switch keys["q"] {
	case "2":
		return ""
	case "1":
		if msg == "OK" {
			return ""
		}
	}
	if id := keys["i"]; id != "" {
		return "\x1b_Gi=" + id + ";" + msg + "\x1b\\"
	}
	return ""
}

// kittyRawError says raw is as many pixels as the command says. PNG needs no
// size keys; raw data may have arrived compressed.
func kittyRawError(keys map[string]string, raw []byte) error {
	if keys["o"] == "z" {
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return errKittyZlib
		}
		raw, err = io.ReadAll(io.LimitReader(zr, kittyImageMaxPixels*4+1))
		_ = zr.Close()
		if err != nil || len(raw) > kittyFileMax {
			return errKittyZlib
		}
	}
	format := keys["f"]
	if format == "" {
		format = "32"
	}
	switch format {
	case "24", "32":
		bpp := 4
		if format == "24" {
			bpp = 3
		}
		w, h := kittyInt(keys, "s"), kittyInt(keys, "v")
		if w <= 0 || h <= 0 || w > kittyImageMaxPixels/h || len(raw) < w*h*bpp {
			return errKittyPicture
		}
		return nil
	case "100":
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > kittyImageMaxPixels/cfg.Height {
			return errKittyPNG
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			return errKittyPNG
		}
		return nil
	}
	return errKittyParam
}

// readKittyImageFile reads a regular file the PTY host can see. A temporary
// Kitty file is removed only after it was read, and only when it is both in
// a temporary directory and unmistakably made for this protocol.
func readKittyImageFile(spec Spec, path string, size, offset int64, temporary bool) ([]byte, error) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		if spec.Cwd == "" {
			return nil, os.ErrInvalid
		}
		clean = filepath.Join(spec.Cwd, clean)
	}
	// Resolve once for the protocol's sensitive-path check. os.Root then
	// opens the resolved parent and refuses a later symlink escape; the
	// returned file stays stable even if its path is renamed.
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, err
	}
	if sensitiveKittyPath(resolved) {
		return nil, os.ErrPermission
	}
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	if sensitiveKittyPath(resolvedParent) {
		return nil, os.ErrPermission
	}
	wantParent, err := os.Stat(resolvedParent)
	if err != nil {
		return nil, os.ErrInvalid
	}
	root, err := os.OpenRoot(resolvedParent)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	openedParent, err := root.Stat(".")
	if err != nil || !os.SameFile(wantParent, openedParent) {
		return nil, os.ErrPermission
	}
	name := filepath.Base(resolved)
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, os.ErrInvalid
	}
	if offset > st.Size() {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	remaining := st.Size() - offset
	if size > 0 {
		remaining = size
	}
	if remaining < 0 || remaining > kittyFileMax {
		return nil, os.ErrInvalid
	}
	raw := make([]byte, remaining)
	if _, err := io.ReadFull(file, raw); err != nil {
		return nil, err
	}
	if temporary && deletableKittyTemp(resolved, spec.Env) {
		if current, err := root.Stat(name); err == nil && os.SameFile(st, current) {
			_ = root.Remove(name)
		}
	}
	return raw, nil
}

// sensitiveKittyPath refuses the filesystem's devices and kernel files
// before opening, as the graphics protocol requires.
func sensitiveKittyPath(path string) bool {
	lower := strings.ToLower(path)
	if strings.ContainsRune(lower, 0) || strings.HasPrefix(lower, `\\.\`) || strings.HasPrefix(lower, `\\??\`) || strings.HasPrefix(lower, `\device\`) || strings.HasPrefix(lower, "globalroot") {
		return true
	}
	if lower == "nul" {
		return true
	}
	for _, root := range []string{"/proc", "/sys", "/dev"} {
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

// deletableKittyTemp applies Kitty's rules for a temporary file.
func deletableKittyTemp(path string, env []string) bool {
	if !strings.Contains(path, "tty-graphics-protocol") {
		return false
	}
	// Variable priority, not every spelling: a later TMPDIR must not be
	// overridden by an earlier TMP.
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		for _, kv := range env {
			if dir, ok := strings.CutPrefix(kv, name+"="); ok && dir != "" {
				if resolved, err := filepath.EvalSymlinks(dir); err == nil {
					dir = resolved
				}
				if kittyWithin(dir, path) {
					return true
				}
			}
		}
	}
	return kittyWithin(os.TempDir(), path)
}

// kittyWithin reports whether path is dir itself or below it.
func kittyWithin(dir, path string) bool {
	if dir == "" {
		return false
	}
	rel, err := filepath.Rel(dir, path)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
