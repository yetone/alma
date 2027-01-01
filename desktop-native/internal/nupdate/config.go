package nupdate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ConfigFile is what the packager writes into the app's resources
// (Contents/Resources on macOS, next to the executable elsewhere), as
// electron-builder writes app-update.yml for the Electron app. Its presence
// is what makes a build "packaged": without it the app falls back to the
// updater it had before (mygo's, disabled in development).
const ConfigFile = "app-update.yml"

// ErrNotPackaged is returned by Load when the app has no ConfigFile.
var ErrNotPackaged = errors.New("nupdate: not a packaged native build")

// Config says where updates come from and what they replace.
type Config struct {
	// URL is the base the feed and its relative file URLs resolve against.
	URL string
	// Channel names the feed: <channel>-mac.yml, <channel>.yml (Windows),
	// <channel>-linux.yml / <channel>-linux-arm64.yml.
	Channel string
	// Product must match the feed's `product:`.
	Product string
	// Version is the running version.
	Version string
	// GOOS and GOARCH pick the feed and the artifact (default: runtime's).
	GOOS, GOARCH string
	// Target is what an update replaces: the .app bundle on macOS, the
	// directory of the executable elsewhere.
	Target string
	// Exe is the running executable (relaunched on Linux and Windows).
	Exe string
	// K2Kind is how this install updates (k2_kinds.go): "" swaps the
	// unpacked zip in, K2KindNSIS runs the installer, K2KindAppImage
	// replaces the AppImage file.
	K2Kind string
}

// Load reads ConfigFile from resources and applies the environment's
// overrides: ALMA_UPDATE_URL and ALMA_UPDATE_CHANNEL. exe is the running
// executable, version the running version.
func Load(resources, exe, version string) (*Config, error) {
	b, err := os.ReadFile(filepath.Join(resources, ConfigFile))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotPackaged
		}
		return nil, err
	}
	c := &Config{URL: DefaultURL, Channel: DefaultChannel, Product: Product, Version: version, GOOS: runtime.GOOS, GOARCH: UpdateArch(runtime.GOOS, runtime.GOARCH, rosettaTranslated()), Exe: exe}
	for _, line := range splitLines(string(b)) {
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		v = unquote(strings.TrimSpace(v))
		switch strings.TrimSpace(k) {
		case "url":
			c.URL = v
		case "channel":
			c.Channel = v
		case "product":
			c.Product = v
		}
	}
	if v := strings.TrimSpace(os.Getenv("ALMA_UPDATE_URL")); v != "" {
		c.URL = v
	}
	if v := strings.TrimSpace(os.Getenv("ALMA_UPDATE_CHANNEL")); v != "" {
		c.Channel = v
	}
	if c.Target, err = InstallTarget(c.GOOS, exe); err != nil {
		return nil, err
	}
	k2DetectKind(c) // k2_kinds.go: NSIS install, AppImage
	return c, nil
}

// UpdateArch is the architecture an update installs. An Intel build that
// runs under Rosetta on an Apple-silicon Mac updates to the arm64 build, as
// electron-updater does; otherwise it would stay an Intel app, translated,
// on every update (Discord: 菜汤Andy).
func UpdateArch(goos, goarch string, translated bool) string {
	if goos == "darwin" && goarch == "amd64" && translated {
		return "arm64"
	}
	return goarch
}

// ConfigText is the ConfigFile the packager writes.
func ConfigText(url, channel string) string {
	return fmt.Sprintf("# Written by cmd/almapack: the native app's update feed (see PACKAGING.md).\nprovider: generic\nurl: %s\nchannel: %s\nproduct: %s\n", quote(url), quote(channel), Product)
}

// InstallTarget is what an update of the app running exe replaces.
func InstallTarget(goos, exe string) (string, error) {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if goos == "darwin" {
		bundle := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
		if !strings.HasSuffix(bundle, ".app") || filepath.Base(filepath.Dir(exe)) != "MacOS" {
			return "", errors.New("nupdate: only an app bundle can update itself")
		}
		return bundle, nil
	}
	return filepath.Dir(exe), nil
}

// OSName is electron-builder's name of an OS in artifact names.
func OSName(goos string) string {
	switch goos {
	case "darwin":
		return "mac"
	case "windows":
		return "win"
	}
	return goos
}

// ArchName is electron-builder's name of an architecture.
func ArchName(goarch string) string {
	switch goarch {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	}
	return goarch
}

// FeedName is the feed file of a channel on a platform, named as
// electron-builder names latest*.yml.
func FeedName(channel, goos, goarch string) string {
	switch goos {
	case "darwin":
		return channel + "-mac.yml"
	case "windows":
		return channel + ".yml"
	}
	if goarch == "amd64" {
		return channel + "-linux.yml"
	}
	return channel + "-linux-" + ArchName(goarch) + ".yml"
}

// ArtifactName is the update zip of a version for a platform.
func ArtifactName(version, goos, goarch, ext string) string {
	return z1ArtifactName(version, goos, goarch, ext)
}

// FeedURL is the feed this configuration reads.
func (c *Config) FeedURL() string {
	return strings.TrimRight(c.URL, "/") + "/" + FeedName(c.Channel, c.GOOS, c.GOARCH)
}

// Enabled reports whether the app can update itself: the target is an
// installed app whose parent directory it can write (an app installed by a
// package manager, such as a .deb under /usr, or an AppImage, is updated
// by that instead).
func (c *Config) Enabled() bool { return c.DisabledReason() == "" }

// DisabledReason says why the app cannot update itself, or "" when it can.
// A Mac app this user cannot write updates with an administrator's
// password (ad1_admin.go).
func (c *Config) DisabledReason() string {
	if c == nil || c.Target == "" {
		return "no install target"
	}
	if c.GOOS == "linux" && os.Getenv("APPIMAGE") != "" && c.K2Kind != K2KindAppImage {
		return "the AppImage could not be found"
	}
	if x4IsPackage(c.K2Kind) {
		if !x4PackageEnabled(c) { // x4_pkg.go: root's /opt, via pkexec
			return "no sudo tool or package manager for the " + c.K2Kind + " package"
		}
		return ""
	}
	if c.GOOS == "darwin" && ad1Translocated(c.Target) {
		return "macOS runs Alma from a translocated copy; move Alma.app to Applications"
	}
	if err := ad1CreateErr(filepath.Dir(c.Target)); err != nil {
		if c.ad1CanElevate(err) {
			return ""
		}
		return err.Error()
	}
	return ""
}
