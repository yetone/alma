package main

// m12: Alma runs on macOS 12 Monterey. Electron Alma ran there, and its
// updater moves those users onto this app (z1_electron.go) without asking
// which macOS they have, so everything the app needs to start must load on
// macOS 12:
//   - the Go executable: mygo links it with -macos=<minimumSystemVersion>
//     (Go 1.27's linker otherwise writes 13.0);
//   - the bundled Node: 23 and later are built for macOS 13.5, so macOS
//     bundles Node 22 (its official builds are for macOS 11) whatever Node
//     runs the packaging, and the native modules are installed for its ABI;
//   - m12CheckMinOS fails the build when a Mach-O in the app is built for a
//     newer macOS than Info.plist's LSMinimumSystemVersion, except the
//     optional pieces in m12LateBinaries, which load only when their feature
//     is used and say so on an older macOS.

import (
	"debug/macho"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// macMinimumSystemVersion is Info.plist's LSMinimumSystemVersion.
	macMinimumSystemVersion = "12.0"
	// darwinNodeVersion is the Node macOS builds bundle (Node 22 LTS, ABI
	// 127): the newest Node whose darwin builds run on macOS 12.
	darwinNodeVersion = "22.23.4"
	darwinNodeMajor   = "22"
)

// m12LateBinary is a Mach-O allowed a newer minimum macOS than the app's:
// what loads it, and what an older macOS gets instead.
type m12LateBinary struct {
	path string // a fragment of the slash path in the app
	why  string
}

// m12LateBinaries are the bundle's optional pieces built for a newer macOS
// than macMinimumSystemVersion. None loads at startup; each feature checks
// the macOS version (or falls back) before using it.
var m12LateBinaries = []m12LateBinary{
	{"/resources/bun/", "Bun 1.1.21+ is built for macOS 13: code runs, previews, plugins and sherpa TTS report it (electron/bunPath.ts)"},
	{"/node_modules/onnxruntime-node/", "local embedding models (onnxruntime 1.21, macOS 13.3), imported on first use: electron/local-embedding-service.ts reports it"},
	{"/node_modules/@fugood/node-whisper-", "speech input (whisper.node, Metal residency sets), loaded by a helper on first use: its error is shown"},
	{"/node_modules/@quickasr/darwin-", "live speech input (quickasr, macOS 13.3): not offered on an older macOS (internal/app/speech_quickasr_darwin.go)"},
	{"/node_modules/sqlite-vec-darwin-", "memory vector search (vec0.dylib): memory is turned off when it does not load (database-sqlite.ts)"},
	{"/node_modules/font-list/libs/darwin/", "the font list helper: font-list falls back to system_profiler"},
	{"/Alma Computer Use.app/", "the Computer Use / Appshots helper (its own LSMinimumSystemVersion 13.0): internal/asdaemon reports it"},
}

// m12Opts are the m12 settings of packer.
type m12Opts struct {
	checkApp    string // -check-macos-min
	nodeVersion string // the bundled Node's version, when known before staging ("22.23.4")
}

// m12Flags registers -check-macos-min (before flag.Parse).
func (p *packer) m12Flags() {
	flag.StringVar(&p.m12.checkApp, "check-macos-min", "", "only check a built Alma.app: every Mach-O in it runs on the app's LSMinimumSystemVersion (m12LateBinaries excepted)")
}

// m12Parsed runs -check-macos-min.
func (p *packer) m12Parsed() (bool, error) {
	if p.m12.checkApp == "" {
		return false, nil
	}
	return true, m12CheckApp(p.m12.checkApp)
}

// m12PinNode runs first in k2Prepare: a macOS build bundles Node
// darwinNodeMajor. A -fetch-node of another major becomes
// darwinNodeVersion; so does a -node (or PATH) Node of another major that
// runs here. A -node for another architecture is left alone (its version
// cannot be asked here); m12CheckMinOS still checks what it is built for.
func (p *packer) m12PinNode() error {
	if p.goos != "darwin" {
		return nil
	}
	why := func(v string) {
		logf("macOS: bundling Node %s, not %s: Alma runs on macOS %s, and Node 23 and later need macOS 13.5", darwinNodeVersion, v, macMinimumSystemVersion)
	}
	if v := strings.TrimPrefix(p.k2.fetchNode, "v"); v != "" {
		if m12Major(v) != darwinNodeMajor {
			why(v)
			p.k2.fetchNode = darwinNodeVersion
		}
		return nil
	}
	if !p.native() {
		return nil
	}
	v := "none"
	if node, err := p.nodeBinary(); err == nil {
		out, err := output("", node, "-p", "process.versions.node")
		if err != nil {
			return err
		}
		if v = strings.TrimSpace(out); m12Major(v) == darwinNodeMajor {
			return nil
		}
	}
	why(v)
	node, err := k2FetchNode(darwinNodeVersion, p.goos, p.goarch)
	if err != nil {
		return err
	}
	p.node, p.m12.nodeVersion = node, darwinNodeVersion
	return nil
}

func m12Major(v string) string {
	major, _, _ := strings.Cut(strings.TrimPrefix(v, "v"), ".")
	return major
}

// m12NodeABI is process.versions.modules of the Node majors bundled.
var m12NodeABI = map[string]string{"20": "115", "22": "127", "24": "137"}

// m12CheckApp checks app against the LSMinimumSystemVersion of its
// Info.plist.
func m12CheckApp(app string) error {
	min, err := m12PlistMinimum(filepath.Join(app, "Contents", "Info.plist"))
	if err != nil {
		return err
	}
	return m12CheckMinOS(app, min)
}

var m12PlistKey = regexp.MustCompile(`<key>LSMinimumSystemVersion</key>\s*<string>([^<]+)</string>`)

func m12PlistMinimum(plist string) (string, error) {
	b, err := os.ReadFile(plist)
	if err != nil {
		return "", err
	}
	m := m12PlistKey.FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("%s: no LSMinimumSystemVersion", plist)
	}
	return strings.TrimSpace(string(m[1])), nil
}

// m12CheckMinOS fails when a Mach-O under app is built for a newer macOS
// than min, other than m12LateBinaries.
func m12CheckMinOS(app, min string) error {
	limit, err := m12ParseVersion(min)
	if err != nil {
		return fmt.Errorf("minimum macOS %q: %w", min, err)
	}
	checked := 0
	late := map[string]int{}
	var bad []string
	err = filepath.WalkDir(app, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		mins, isMacho := m12MinOS(path)
		if !isMacho {
			return nil
		}
		checked++
		rel, _ := filepath.Rel(app, path)
		rel = filepath.ToSlash(rel)
		for _, v := range mins {
			if v <= limit {
				continue
			}
			if lb, ok := m12Late(rel); ok {
				late[lb.why]++
				return nil
			}
			bad = append(bad, fmt.Sprintf("%s (macOS %s)", rel, m12FormatVersion(v)))
			return nil
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("built for a newer macOS than LSMinimumSystemVersion %s (Alma would not start there; build it for %s, or, when it loads only on use and its feature says so on an older macOS, add it to m12LateBinaries):\n  %s", min, min, strings.Join(bad, "\n  "))
	}
	logf("Minimum macOS check: %d Mach-O files run on macOS %s", checked-m12Sum(late), min)
	for _, lb := range m12LateBinaries {
		if n := late[lb.why]; n > 0 {
			logf("  newer macOS, optional (%d): %s", n, lb.why)
		}
	}
	return nil
}

func m12Sum(m map[string]int) (n int) {
	for _, v := range m {
		n += v
	}
	return n
}

func m12Late(rel string) (m12LateBinary, bool) {
	for _, lb := range m12LateBinaries {
		if strings.Contains("/"+rel, lb.path) {
			return lb, true
		}
	}
	return m12LateBinary{}, false
}

// Load commands that carry a Mach-O's minimum macOS.
const (
	m12LCVersionMinMacOSX = 0x24
	m12LCBuildVersion     = 0x32
	m12PlatformMacOS      = 1
)

// m12MinOS reports the minimum macOS of each architecture of the Mach-O at
// path (isMacho false for any other file). A slice that does not say is
// left out.
func m12MinOS(path string) (mins []uint32, isMacho bool) {
	var files []*macho.File
	if ff, err := macho.OpenFat(path); err == nil {
		defer ff.Close()
		for _, a := range ff.Arches {
			files = append(files, a.File)
		}
	} else if errors.Is(err, macho.ErrNotFat) {
		f, err := macho.Open(path)
		if err != nil {
			return nil, false
		}
		defer f.Close()
		files = append(files, f)
	} else {
		return nil, false
	}
	for _, f := range files {
		if v, ok := m12FileMinOS(f); ok {
			mins = append(mins, v)
		}
	}
	return mins, true
}

func m12FileMinOS(f *macho.File) (uint32, bool) {
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) < 16 {
			continue
		}
		switch f.ByteOrder.Uint32(raw[0:4]) {
		case m12LCBuildVersion:
			if f.ByteOrder.Uint32(raw[8:12]) == m12PlatformMacOS {
				return f.ByteOrder.Uint32(raw[12:16]), true
			}
		case m12LCVersionMinMacOSX:
			return f.ByteOrder.Uint32(raw[8:12]), true
		}
	}
	return 0, false
}

// m12ParseVersion is "12.0" or "13.5.1" as a Mach-O version (xxxx.yy.zz).
func m12ParseVersion(s string) (uint32, error) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) == 0 || len(parts) > 3 {
		return 0, fmt.Errorf("not a version")
	}
	var n [3]uint64
	for i, p := range parts {
		v, err := strconv.ParseUint(p, 10, 16)
		if err != nil || (i > 0 && v > 0xff) {
			return 0, fmt.Errorf("not a version")
		}
		n[i] = v
	}
	return uint32(n[0]<<16 | n[1]<<8 | n[2]), nil
}

func m12FormatVersion(v uint32) string {
	s := fmt.Sprintf("%d.%d", v>>16, v>>8&0xff)
	if v&0xff != 0 {
		s += fmt.Sprintf(".%d", v&0xff)
	}
	return s
}

// m12Version is a Mach-O version as m12MinOS returns it (tests).
func m12Version(major, minor uint32) uint32 { return major<<16 | minor<<8 }
