# Packaging the native app

`cmd/almapack` builds a distributable Alma: the Go client (mygo) with the
Alma backend inside it — the headless `alma-server` bundle, a Node runtime,
and the native modules built for that Node's ABI — signed when an identity
is configured, notarized when credentials are, plus an update zip and an
electron-builder feed on Electron's own `latest` channel, so installed
Electron apps update to it (see "Taking over Electron Alma").

```sh
cd desktop-native
scripts/package.sh                       # = go run ./cmd/almapack
scripts/package.sh -self-test            # and prove the result starts its server
scripts/package.sh -target darwin/amd64 -node ~/node-v22-darwin-x64/bin/node
```

Run it on the OS you package for (macOS on mac1, Windows on windows-pc,
Linux in WSL; see "Verified" below). Output goes to `build/package/`:

```
build/package/app/<goos>-<goarch>/   Alma.app, or Alma.exe / alma and its files
build/package/release/               alma-<v>-<mac|win|linux>-<arch>.zip (+ .dmg, Windows .exe
                                     installer, Linux .AppImage/.deb/.rpm), each with a .blockmap
                                     latest-mac.yml / latest.yml / latest-linux[-arm64].yml
build/.pack/<goos>-<goarch>/         the generated mygo project (mygo.json + resources)
```

## Flags and environment

| Flag | Env | Default |
| --- | --- | --- |
| `-repo` | `ALMA_REPO` | parent of desktop-native: the Alma repo with `bin/server.mjs`, `node_modules`, `scripts/build-server-package.ts` |
| `-target` | | host `GOOS/GOARCH` (`darwin/universal` is refused: Node and its natives are per arch) |
| `-node` | `ALMA_NODE` | `node` on PATH (required when cross packaging) |
| `-version` | `ALMA_NATIVE_VERSION` | the repo's `package.json` version |
| `-channel` | `ALMA_UPDATE_CHANNEL` | `latest` (Electron's: feeds `latest-mac.yml`, `latest.yml`, `latest-linux[-arm64].yml`) |
| `-feed-url` | `ALMA_UPDATE_URL` | `https://updates.alma.now/` |
| `-out` | | `build/package` |
| `-notes FILE` | | release notes (Markdown) for the feed |
| `-rebuild-server` | | run `pnpm build:server` first (otherwise only when `bin/server.mjs` or a worker bundle beside it is missing) |
| `-dmg` | | also make a disk image (macOS) |
| `-installer` | | also let mygo make its Windows installer (on by default for windows targets; `-installer=false` leaves it out) |
| `-vendor` | `ALMA_VENDOR` | `fetch`: download bun, uv, rtk and lark-cli at origin's versions, SHA-256 checked, and build `bin/tui.mjs` / `bin/alma-computer-use-mcp.mjs` when missing; `repo`: the checkout's `vendor/` as it is; `none` |
| `-fetch-node V` | `ALMA_FETCH_NODE` | download Node `V` for the target from nodejs.org, checked against its `SHASUMS256.txt` (cross builds, e.g. `darwin/amd64` on an arm64 Mac) |
| `-win-install-dir` | `ALMA_WIN_INSTALL_DIR` | `Alma`: the NSIS folder under `%LOCALAPPDATA%\Programs`, Electron's |
| `-electron-takeover` | `ALMA_ELECTRON_TAKEOVER=0` turns it off | on: the NSIS installer uses Electron's uninstall entry and folder and removes its files; the deb/rpm move `/usr/bin/alma` from `/opt/Alma` (z1, `cmd/almapack/z1_electron.go`) |
| `-appimage` | | Linux: also make `alma-<v>-linux-x86_64.AppImage` (`arm64`) (default on; skipped without `mksquashfs` unless given) |
| `-verify DIR` | | only verify a release folder (below) |
| `-publish DIR` `-publish-url URL` `-upload-cmd CMD` | | only publish a release folder (below) |
| `-self-test` | | run the packaged app's `--self-test` (host target only) |
| `-skip-feed` | | no zip, no feed |
| | `ALMA_NATIVE_IDENTIFIER` | bundle id / AppUserModelID, default `com.yetone.alma`, Electron's (Squirrel.Mac requires it) |
| | `ALMA_WIN_SIGN_COMMAND` | mygo `windows.signCommand` (wins over `WIN_CSC_LINK`) |
| `-server-patches DIR` | `ALMA_SERVER_PATCHES` | `server-patches/`: the `SERIES` of server changes, upstream (`-`, marker checked) or applied to a copy of the repo before `pnpm build:server`; `none` ships the repo's `bin/server.mjs` unpatched (warned) |
| `-rpm` | | Linux: also make the `.rpm` (default on) |
| `-require-signing` | `ALMA_REQUIRE_SIGNING=1` | fail before building unless the target will be signed (and notarized on macOS) |
| `-require-analytics` | `ALMA_REQUIRE_ANALYTICS=1` | fail before building without `VITE_PUBLIC_POSTHOG_KEY` (env or repo `.env*`); implied by `-require-signing`. The release job passes alma-releases' `VITE_PUBLIC_POSTHOG_KEY`/`VITE_PUBLIC_POSTHOG_HOST` secrets, as `build-platform.yml` does for Electron |
| `-sign-dry-run` | | print the signing/notarization commands a signed release runs (secrets redacted), then package unsigned |
| | `WIN_CSC_LINK` / `CSC_LINK`, `WIN_CSC_KEY_PASSWORD` / `CSC_KEY_PASSWORD` | the Authenticode certificate (path or base64) and its password, as electron-builder reads them |

## What gets bundled

```
Alma.app/Contents/Resources/        (Windows/Linux: next to the executable)
  app-update.yml                    feed URL + channel of this build (marks it "packaged")
  alma-server/
    runtime/alma-server[.exe]       the Node the natives were installed for, renamed (z1): Activity
                                    Monitor, Task Manager and ps show Alma's server; on Windows it
                                    carries Alma's version information and icon
    runtime/node                    macOS/Linux: a link to alma-server, for what the server spawns
                                    as `node`; Windows: the app makes runtime\node.exe, a hard
                                    link, when it starts the server (sidecar/z1_runtime.go)
    lib/server.mjs                  the repo's bin/server.mjs (pnpm build:server)
    lib/tui.mjs                     when the repo has it
    lib/*.worker.js                 the worker bundles build-server.ts writes beside server.mjs
                                    (scripts/server-workers.ts); packaging fails without them
                                    and --self-test checks them
    lib/node_modules/               RUNTIME_PACKAGES + @fugood/whisper.node
    resources/                      bundled-skills, cli/alma, tts, chrome-extension,
                                    AppIcons, web, bun/ uv/ rtk/ lark-cli/ (fetched, -vendor)
                                    macOS: CalTool.app, SimTool.app, HapticTool.app
    caltool/CalTool.app             macOS: symlink to ../resources/CalTool.app
    VERSION
```

- **Vendor tools** (k2, `cmd/almapack/k2_vendor.go`): origin's
  `pnpm download-vendors` (`scripts/download-{bun,uv,rtk,lark-cli}.ts`)
  fetches bun 1.3.14, uv 0.6.6, rtk v1.3.0 (oss edition) and lark-cli 1.0.51 and
  electron-builder ships them as `Resources/<tool>`. almapack fetches the
  same archives for the target (darwin/linux/win32 × x64/arm64; rtk has no
  win32-arm64), checks a SHA-256 pinned in the table (origin's scripts check
  none), keeps the same files (`bun/.version` too), and caches them in the
  user cache dir. It reads each version constant from the repo's script and
  fails when the repo moved on, so the pins are bumped with origin. With
  `-vendor repo`, a `vendor/<tool>/<platform>` must hold binaries of the
  target. `bin/tui.mjs` and `bin/alma-computer-use-mcp.mjs` are built with
  `pnpm build:tui` / `build:computer-use-mcp` when missing, as origin's
  `build` script does.
- **Architecture check** (k2): after the build, every Mach-O, ELF and PE file
  in the app must hold code for the target arch, except other-arch folders a
  module picks from at run time (`prebuilds/<os>-<arch>`, node-pty's
  `conpty/<v>/win10-arm64`). Cross builds pass `--force` to npm so it
  installs the target's named platform packages.
- **Runtime packages** are read from `RUNTIME_PACKAGES` in the repo's
  `scripts/build-server-package.ts`, so both stay one list (with a fallback
  copy in `stage.go`). Each one gets the version installed in the repo, else
  the range in its `package.json`. They are installed with the npm that ships
  with the bundled Node, and `node` on PATH is the bundled one, so install
  scripts build for its ABI. On a host build, the load check (better-sqlite3,
  node-pty, @napi-rs/canvas, sqlite-vec) must pass, or the build fails. After
  that, prebuilds for other platforms are pruned.
- **Speech input**: `@fugood/whisper.node` and its default build for the
  target, `@fugood/node-whisper-<platform>-<arch>`, are pinned to the same
  version (plus `@fugood/node-whisper-win32-<arch>-vulkan` on Windows for GPU
  acceleration with automatic CPU fallback when Vulkan is absent or fails to
  initialize). They live in `lib/node_modules`, where `spFindWhisper`
  (`internal/app/speech_whisper.go`) looks; `ALMA_WHISPER_NODE` and
  `ALMA_WHISPER_MODULE` still override that lookup. Unused GPU/browser builds
  (CUDA and WASM everywhere, and Vulkan on non-Windows targets) are removed.
  A host build checks that `loadWhisperModule()` resolves (and on Windows,
  that `loadWhisperModule('vulkan')` loads Vulkan or falls back cleanly to
  CPU).
- **Live speech input**: `quickasr` and its build for the target,
  `@quickasr/<platform>-<arch>` (about 23 MB, GPU included), are pinned to
  the version in `package.json` in the same way and found by `spFindModule`
  (`ALMA_QUICKASR_NODE` and `ALMA_QUICKASR_MODULE` override it). There is no
  build for Windows on ARM, and the macOS one needs 13.3: Settings does not
  offer it there. A host build checks that it loads.
- **mygo.json** is generated:
  - name, slug, identifier and version, with `main` set to this module's import path;
  - the icon `resources/icon.png` and `urlSchemes: ["alma"]`;
  - macOS `minimumSystemVersion` 12.0, plus Electron's Info.plist strings: microphone, calendars, and the category.
  - Keys under `macos.infoPlist` in desktop-native's own `mygo.json` override these defaults, so the `NSMicrophoneUsageDescription` added there is kept.
- **Entitlements**: `packaging/entitlements.mac.plist` is a copy of Electron's
  `build/entitlements.mac.plist`. It grants JIT, unsigned executable memory,
  library validation off, dyld env, apple-events, and
  `device.audio-input`. Both the app and, through mygo
  `helperEntitlements`, `alma-server/runtime/node` carry it, because Node runs
  JIT code under the hardened runtime.

### Server patches (x4, `cmd/almapack/x4_serverpatch.go`)

The native app needs server routes Electron's main process did not need.
Since 57fd8091 (2026-11-08) all of them are in origin/main's `electron/`,
and the patch files are gone: every `server-patches/SERIES` line is
`- <marker>`. almapack builds the repo's own server (`pnpm build:server`
when `bin/server.mjs` is missing or with `-rebuild-server`) and checks the
bundle contains every marker, so a server without one of these routes
fails the build.

A future server change the native app needs before it lands on main goes
back in as `<name>.patch <marker>`: a unified diff (`diff -ruN a/electron
b/electron`) that almapack applies to a copy of the repo in
`build/.pack/server-src` (a pure Go applier: hunks may move, but every
context line must match; a patch already in the repo is skipped) before
building there. `X4_ORIGIN=<checkout> go test -run X4RealServerPatches
./cmd/almapack` checks the series against a checkout.

### macOS helper apps (x4, `cmd/almapack/x4_machelpers.go`)

origin ships `caltool/CalTool.app`, `simtool/SimTool.app` and
`haptictool/HapticTool.app` as extraResources. almapack runs each one's
`build.sh` in a copy under `build/.pack/helpers/` (universal, ad hoc signed
with its identifier) and stages it in `alma-server/resources`, where the
server looks (`process.resourcesPath`); a helper that does not build falls
back to the repo's prebuilt app with a warning, and with neither the build
fails. `calendarDateSources.ts` looks at `getAppPath()/caltool/CalTool.app`
in a headless server: the sidecar sets `ALMA_APP_PATH` to the bundle and
`alma-server/caltool/CalTool.app` links to the staged app.
`alma-macos-window.node` is not shipped: the native app does its own window
chrome.

## Sidecar resolution (`internal/sidecar`)

`sidecar.Resolve()` picks the backend in this order:

1. `ALMA_SERVER_CMD`, as before.
2. The bundle: `BundleDir(exe)/runtime/alma-server lib/server.mjs` (an
   older bundle's `runtime/node` still works). Its env is:
   - `ALMA_RESOURCES_PATH=<bundle>/resources`;
   - `PATH` with `runtime/` prepended, so the alma CLI and skills find this node;
   - `ALMA_NATIVE_BUNDLE=1`;
   - `ALMA_APP_PATH=<bundle>` (the headless server's `getAppPath()`).
3. The legacy `bin/alma-server[.cmd]` next to the executable.
4. Development: `node bin/server.mjs`, found by walking up from the working
   directory, then from the executable.

`Start` keeps its behaviour: attach to a server already on the port, else
spawn. `StartWith(ctx, Options{Port, Attach, DataDir, Env, Output})` is what
the self-test uses, so it never attaches to, or writes into, a running Alma.

## Signing and notarization (macOS)

- `ALMA_MAC_SIGN_IDENTITY` (or electron-builder's `CSC_NAME`) is passed to
  `mygo build -sign`. It signs with the hardened runtime, a timestamp and
  the entitlements above. Nested code (node, `.node`, `.dylib`) is signed
  too. Without an identity the build is signed ad hoc, which runs on that Mac
  only.
- `codesign --verify --deep --strict` always runs.
- Notarization (`xcrun notarytool submit --wait`, then `stapler staple`) runs
  only when there is an identity and one set of credentials:
  - `APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER`;
  - `APPLE_ID`, `APPLE_APP_SPECIFIC_PASSWORD`, `APPLE_TEAM_ID`;
  - `APPLE_KEYCHAIN_PROFILE` (+ `APPLE_KEYCHAIN`).

  `ALMA_SKIP_NOTARIZE=1` forces a skip. A `-dmg` is signed and notarized the
  same way.
- Like electron-builder's `entitlementsInherit`, every executable, library
  and code bundle among the resources (node, `.node`, `.dylib`, the helper
  apps) is signed with the app's entitlements (mygo `helperEntitlements`,
  generated by `x4Config`). `NSLocalNetworkUsageDescription` is origin's.
- With an identity set, almapack checks up front that `security
  find-identity -v -p codesigning` lists it and that notarization
  credentials are set (or `ALMA_SKIP_NOTARIZE=1`), instead of shipping a
  signed but unnotarized app.
- Windows (x4, `cmd/almapack/x4_sign.go`): `ALMA_WIN_SIGN_COMMAND` becomes
  mygo's `windows.signCommand`. Otherwise `WIN_CSC_LINK`/`CSC_LINK` (a path
  or base64 .pfx) signs the executable, the installer and its uninstaller
  with electron-builder's arguments, sha1 then sha256 nested:
  `signtool sign /t http://timestamp.digicert.com /f <pfx> /fd sha1 /d Alma /p <pw> /debug <file>`, then
  `signtool sign /tr http://timestamp.digicert.com /f <pfx> /fd sha256 /td sha256 /d Alma /as /p <pw> /debug <file>`
  (osslsigncode `-t/-ts -pkcs12 -h -n -nest -pass` off Windows). mygo runs
  `almapack -x4-win-sign %1` for each file; the certificate path and the
  password stay in the environment and never go into `mygo.json`.
- Linux packages are not signed (origin's are not either).
- `-require-signing` fails up front without the target's credentials;
  `-sign-dry-run` prints the commands, secrets redacted, and builds
  unsigned.

Only ad hoc signing and dry runs have been exercised. No real identity or
certificate was used to build or test this.

## Linux packages (x4, `cmd/almapack/x4_linuxpkg.go`, `x4_rpm.go`)

Like origin (electron-builder's deb, rpm and AppImage targets), a Linux
release holds `alma-<v>-linux-<arch>.deb` and `.rpm`, each with a
blockmap and in the feed. The deb is mygo's (installed in `/opt/alma`, a
`.desktop` entry and icons), with `/opt/alma/package-type` saying `deb`;
the rpm is written in Go from the same files (rpm v4 header with SHA-256
file digests, a gzip cpio payload, `Requires` from the ELF sonames of
`alma` and the bundled node, the desktop/mime/icon cache refresh as
`%post`/`%postun`) with `package-type` saying `rpm`.

The updater (`internal/nupdate/x4_pkg.go`) reads `package-type` next to
the executable. A deb or rpm install updates as electron-updater's
DebUpdater/RpmUpdater do: the whole package is downloaded (no blockmap
delta), checked, and after the app quits a helper installs it through the
first of pkexec (`--disable-internal-agent`), gksudo, kdesudo and beesu
with `dpkg -i … || apt-get install -f -y`, or dnf / yum / zypper
(`--allow-unsigned-rpm`) / `rpm -Uvh --force`, then relaunches the app.
A failed install leaves `failed` in the work dir and relaunches the old
version. Without a sudo tool or package manager the updater reports
updates unsupported.

## Updates: Electron's channel

Native builds are published where the Electron app looks for updates
(user decision 2026-11-05: installed Electron apps move to the native one
through Electron's own auto-update), with electron-builder's names
(`internal/nupdate/z1_latest.go`):

| | Feed | Artifacts (`${name}-${version}-${os}-${arch}.${ext}`, name `alma`) |
| --- | --- | --- |
| macOS | `latest-mac.yml` | `alma-<v>-mac-arm64.zip`, `-x64.zip` (+ `.dmg`) |
| Windows | `latest.yml` | `alma-<v>-win-x64.exe` (installer), `alma-<v>-win-x64.zip` |
| Linux | `latest-linux.yml`, `latest-linux-arm64.yml` | `alma-<v>-linux-x86_64.AppImage`, `alma-<v>-linux-amd64.deb`, `alma-<v>-linux-x86_64.rpm`, `.zip` |

- `path`/`sha512` at the top of each feed name the file electron-updater
  installs from (`z1FeedPath`): the NSIS installer on Windows, the AppImage
  on Linux, the arm64 zip on macOS; `files` lists every artifact, so
  electron-updater's MacUpdater picks the zip for its arch and
  DebUpdater/RpmUpdater the package.
- Every native feed carries `product: alma-native`. electron-updater
  ignores the field; the native updater refuses a feed without it, so a
  native app is never offered an Electron build. Once a native version is
  published, an Electron build must not be published on `latest` again.

### Taking over Electron Alma (z1)

What makes each package install over the Electron one
(`cmd/almapack/z1_electron.go`):

- **macOS** (Squirrel.Mac via electron-updater's MacUpdater): the bundle id
  is Electron's `com.yetone.alma`, the app is `Alma.app`, it is signed by
  the same Developer ID team (Squirrel requires the update to satisfy the
  running app's designated requirement), `CFBundleVersion` is the version
  (higher than any Electron one), and it registers `alma://`. ShipIt
  replaces the whole bundle in place and relaunches it.
- **Windows** (NsisUpdater runs the installer with `--updated /S
  --force-run`): the installer uses Electron's uninstall entry, the GUID
  electron-builder derives from `com.yetone.alma`
  (`53efb302-dbc3-52a1-8bb5-041beae96976`, mygo `windows.uninstallKey`),
  installs into Electron's `%LOCALAPPDATA%\Programs\Alma` (or the folder
  the user chose, from `HKCU\Software\<guid>\InstallLocation`), deletes
  Electron's files there (`resources\`, `locales\`, the Chromium DLLs and
  paks, `Uninstall Alma.exe`) and its `HKCU\Software\<guid>` key, makes the
  desktop and taskbar shortcuts Electron had again for `Alma.exe`, keeps the
  Start menu shortcut and `alma://`, and on `--force-run` starts the app.
  NsisUpdater checks `publisherName` only when the Electron build has one in
  `app-update.yml`; then the native installer must be Authenticode signed
  by that publisher.
- **Linux**: the AppImage replaces the running one (AppImageUpdater); the
  app exits at once when started with `APPIMAGE_EXIT_AFTER_INSTALL=true`
  (install on quit). The deb and rpm are the same package `alma`; their
  postinst/%post remove Electron's `update-alternatives` entry for
  `/opt/Alma/alma` and point `/usr/bin/alma` at `/opt/alma/alma`. The
  package also ships `/opt/Alma/alma` as a link to `/opt/alma/alma`.
  DebUpdater and RpmUpdater relaunch that path once the package manager
  returns. Because the new package ships the same path, neither dpkg nor rpm
  removes it with Electron's files. The rest of `/opt/Alma` goes; rpm's
  `%posttrans` removes the directories fpm left unowned.
- **Feed order**: the file Electron installs leads `files` and is `path`
  (Windows: the NSIS installer; Linux: the AppImage; macOS: the arm64
  zip). AppImageUpdater looks for `.AppImage` in the lowercased URL, never
  finds it, and takes the first file that is not a deb, rpm or pacman, so
  with the zip first it installed the zip as the AppImage.
- **First launch** (`internal/app/z1_electron_migrate.go`), before the first
  window, once (marker `<config>/alma-native/electron-imported`):
  - Electron's `window-state.json` becomes mygo's `{"main": …}` (in place
    on macOS and Windows, where Electron's userData is mygo's
    PathUserData; copied from `~/.config/alma` to `~/.config/Alma` on
    Linux), and `quick-chat-window-state.json` is kept;
  - Electron's localStorage (the `file://` origin's LevelDB, UTF-8 and
    UTF-16 values) goes into the native stores: unread threads, the
    external-threads toggle, panel geometry and widths, the skipped update
    version and the rest of the UI prefs; keys the native app already has
    are kept;
  - Electron's login item (Windows `Run\com.yetone.alma`) is carried over
    with the native login argument;
  - electron-updater's download cache (`alma-updater`, and
    `com.yetone.alma.ShipIt` on macOS) is removed.

  The server's data (`~/.config/alma`, `ALMA_DATA_DIR`) is the same
  directory Electron's server used, so threads, settings and providers need
  no import. `ALMA_NO_ELECTRON_IMPORT=1` skips the import.

- The feed is electron-builder's format, with these fields:
  - `version`, `files[{url, sha512 (base64), size}]`, `path`, `sha512`;
  - `releaseDate`, `releaseNotes`;
  - plus `product`.

  Arm64 and x64 mac zips of one version share `latest-mac.yml`: packaging
  the second arch merges into the existing feed.
- `app-update.yml` in the resources holds `url` and `channel`. At run time,
  `ALMA_UPDATE_CHANNEL` and `ALMA_UPDATE_URL` override it, for example to
  point at a beta channel or at a local test feed.
- The mac feed lists the zip (what updates use, as Squirrel.Mac does) and,
  with `-dmg`, the dmg; Windows' lists the NSIS installer and the zip;
  Linux's the AppImage, the zip, the deb and the rpm. Every artifact gets a `.blockmap`.
- **Verify and publish** (k2, `cmd/almapack/k2_publish.go`), origin's
  `publish-platform.yml` for a release folder:
  - `almapack -verify DIR`: every feed parses, has `product: alma-native`,
    and every file it lists is in `DIR` with its size and sha512; its
    blockmap, if any, covers the file; `path` is among the files.
  - `almapack -publish DIR -publish-url https://updates.alma.now/
    -upload-cmd '<cmd>'`: verifies, then for each feed fetches the live one
    and holds it back when the host already serves a newer version; uploads
    artifacts and blockmaps (4 at a time, 4 tries each) before the feeds
    (one at a time), so a feed never points at a missing file; then fetches
    every uploaded file from the URL and compares size and sha512. The
    upload is whatever `<cmd>` does with `$FILE` (local path) and `$NAME`
    (published name), e.g. `aws s3 cp "$FILE" "s3://bucket/$NAME"`:
    almapack holds no credentials. Only a local host has been used
    (`TestK2Publish`).

### Updater (`internal/nupdate`)

- `Check` fetches `<url>/<channel>[-mac|-linux[-arm64]].yml`. It refuses a
  feed without `product: alma-native`, and it only accepts https URLs, or
  http on loopback. It returns `ErrNoUpdate` unless the feed version is
  newer than the app's version (semver, so prereleases sort lower).
- `Install`:
  1. Downloads the zip for this OS and arch into
     `<parent of app>/.<name>.update-*`, so the swap stays on one volume, and
     checks the size and sha512.
  2. Unpacks it: `ditto` on macOS; elsewhere Go's unzip, which refuses `..`
     paths and symlinks that escape the dir. The zip must hold exactly one
     top-level entry.
  3. On macOS, verifies the new app:
     - the same `CFBundleIdentifier`;
     - `CFBundleShortVersionString` equal to the feed version;
     - if the running app is validly signed, the new one must be too, with the same TeamIdentifier.
  4. Starts a detached helper (sh with setsid, or PowerShell with
     CREATE_NO_WINDOW: with DETACHED_PROCESS powershell.exe exits at once). The helper waits for this pid, moves the old app
     aside, moves the new one in (rolling back if that fails), relaunches
     if asked, and deletes the work dir. Stale work dirs older than 24 h are
     removed on the next install.
- **Install kinds** (k2, `internal/nupdate/k2_kinds.go`), as
  electron-updater's `NsisUpdater` and `AppImageUpdater`:
  - An app with `Uninstall.exe` next to it (mygo's NSIS installer put it
    there) downloads the feed's `alma-<v>-win-<arch>.exe` as
    `alma-next.exe` (a name with "install"/"setup" in it makes Windows ask
    for elevation), checks it is a PE and, when the running app is
    Authenticode signed, that it is validly signed by the same subject, and
    keeps it as the base of the next differential download. Once the app
    has quit, a PowerShell helper runs it `/S /D=<install dir>`, so the
    uninstall entry, shortcuts and URL scheme stay current, and relaunches
    if asked. A feed without an installer falls back to the zip swap.
  - An app run from an AppImage (`$APPIMAGE`) downloads the feed's
    `.AppImage` next to it (differential against the running AppImage),
    checks the type 2 magic, and once the app has quit moves it over the old
    file, or to the new version's name when the old one's name carries the
    old version (`Alma-1.0.0.AppImage` -> `Alma-1.1.0.AppImage`).
  - `ALMA_UPDATE_KIND=zip` turns detection off.
- `Config.Enabled()` is false when the app's parent directory (an
  AppImage's folder) is not writable.
- UI: `internal/app/pkgupd_updater.go` adapts both updaters to the existing
  About and chat-view updater UI. A packaged build, one with
  `app-update.yml`, uses `nupdate`. Any other build keeps `mygo.Updater` as
  before. "Restart to update" marks the relaunch and quits, so the helper
  can swap and reopen the app. `mygo.App.Relaunch` is not used here because
  it would reopen the old bundle.

### `/api/update` (k2, `internal/app/k2_update_host.go`)

In Electron, `GET /api/update/status` and `POST /api/update/{check,download,install}`
(`alma update ...`, the web UI) drive electron-updater in the server's
process. The native app runs that server as a headless sidecar, so the server
(`electron/update-native-host.ts`, once k2-update-host.patch) forwards
them to the app:

- On every backend connect the app serves a loopback endpoint (random port,
  24-byte token checked in constant time) and registers it with
  `POST /api/update/native-host {url, token}` (loopback callers only),
  again every 30 s, as a restarted sidecar forgets it. A server without the
  route (404) is logged once and left alone.
- The server forwards the four routes while the app answers; when it does
  not (the app quit) it drops the host and falls back to electron-updater.
- The answers are auto-updater.ts's bodies, from the state the About page
  uses (`aboutUpd`), so `alma update`, the About page and the restart prompt
  agree: status gives AppInfo with an AutoUpdateStatusPayload; check gives
  `update-available` / `update-downloaded` / `update-not-available` /
  `error` / `unsupported` with origin's messages ("Update check is already
  running.", "Auto-update is only available for distribution builds.");
  download answers `{success, error?}` when it is done; install answers
  `{status: 'installing'}` and restarts into the update a second later.
  `general.autoDownloadUpdates` (only when `true`, as origin) downloads
  after a check.
- `TestE2EK2UpdateHost` (e2e tag) runs it against a patched server.

## Self-test

`Alma --self-test [--allow-dev]` opens no window. It:

- resolves the backend, which must be the bundled one unless `--allow-dev`;
- creates a sandbox: a temporary dir, or `ALMA_SELFTEST_DATA_DIR`, with its own HOME, USERPROFILE, XDG and APPDATA dirs and its own data dir;
- picks a free port and never attaches to an existing server;
- starts the server and checks `GET /api/health`;
- checks that the server's worker bundles (`lib/*.worker.js`, as `scripts/server-workers.ts` lists them) are there and parse under the bundled Node;
- loads `@fugood/whisper.node` from the bundle as the speech helper would;
- prints a JSON report, also written to `ALMA_SELFTEST_REPORT`, which is how Windows gets it since `Alma.exe` is a GUI app;
- exits 0 when everything passed.

`almapack -self-test` runs it with HOME, `ALMA_DATA_DIR`, `ALMA_PORT` and
`ALMA_SERVER_CMD` cleared or sandboxed.

`Alma --self-test --update <feed base URL>` runs the packaged updater
against that feed, then exits, and the helper swaps the new app in (or
runs the installer, or moves the AppImage). Its report (with `kind`) also
goes to `ALMA_SELFTEST_REPORT`.
`scripts/package-update-e2e.sh` (macOS) uses it to run the update end to end:

1. Package 0.0.1 and 0.0.2.
2. Install 0.0.1 in a temp dir and serve 0.0.2's release dir on 127.0.0.1.
3. Update, then wait until the installed app reports 0.0.2.
4. Check that codesign verifies, that no work dir is left behind, and that the swapped app passes `--self-test`.

## Tests

- `go test ./internal/nupdate` covers:
  - the feed format, round-tripped against electron-builder output;
  - semver;
  - file naming;
  - config and env overrides;
  - check, then install, then the helper swapping in a fake app from a local httptest feed after its stand-in process dies, including the relaunch marker;
  - a bad sha512, a different app or version (macOS), and an Electron feed (no marker);
  - URL policy and zip-slip.
- `go test ./internal/sidecar` covers bundle resolution, `BundleDir`, and `StartWith` without attaching.

## Verified (2026-11-02)

- **macOS, mac1 (arm64, Node 22.22.0, ABI 127):**
  - The `.app` is 288 MB and the zip 128 MB.
  - Natives and whisper.node load. `codesign --verify --deep --strict` passes, ad hoc.
  - `audio-input` and the other entitlements are on the app and on node, and Info.plist carries the microphone, calendars and URL scheme entries.
  - `--self-test` passed: bundled server, health 200 in about 0.9 s, whisper loaded.
  - The update e2e passed for 0.0.1 → 0.0.2.
- **Linux, WSL `ubuntu-wsl` (amd64, Node 22.23.4):**
  - The layout plus mygo's `.deb`, tar.gz, PKGBUILD and install.sh, and a 143 MB zip.
  - `--self-test` passed with the bundled server and whisper (`node-whisper-linux-x64`, GPU variants pruned).
  - `go test ./internal/nupdate ./internal/sidecar` passes, including the non-macOS relaunch path.
- **Windows, windows-pc (amd64):**
  - The layout and a 149 MB zip.
  - `--self-test` passed with the bundled `node.exe`, health 200 in about 2.2 s, and whisper (`node-whisper-win32-x64`).

## Verified (2026-11-04, k2)

- **mac1 (macOS arm64):**
  - `go vet ./...` is clean with no tags, with `-tags e2e`, with `GOOS=windows` and with `GOOS=linux`.
  - `go test ./internal/app ./internal/nupdate ./cmd/almapack` passes.
  - `TestE2EK2UpdateHost` passes on port 24811 against a server with `k2-update-host.patch` applied. It covers status, check, download, install and relaunch, the error paths, the token and loopback checks, and fallback to the server once the app has closed.
  - `scripts/package-update-e2e.sh`: the zip update from 0.0.1 to 0.0.2 passes.
  - The darwin/amd64 cross build (`-fetch-node 22.22.0 -dmg`) produces Mach-O x86_64. The arch check passes for 16 binaries.
  - The feed (zip, dmg and blockmaps) passes `-verify`. The x64 build was not run, because mac1 has no Rosetta.
- **WSL `ubuntu-wsl` (Linux amd64):** `scripts/k2-update-e2e-linux.sh` passes.
  - A 0.0.1 AppImage updates itself from a local feed to 0.0.2, both in place and under a versioned file name.
  - The vendor tools were fetched and their hashes checked.
- **windows-pc (Windows 11 amd64):** `scripts/k2-update-e2e-win.ps1` passes.
  - The 0.0.1 NSIS installer installs silently into a temp folder.
  - `--self-test --update` against a local feed reports `kind: nsis`, offers 0.0.2 and stages it.
  - After the app quits, the installer runs `/S /D=<dir>`. The uninstall entry then reports 0.0.2, nothing is left behind, and 0.0.2 self-tests.
  - The script then uninstalls and restores the machine's `alma://` key.

## Verified (2026-11-05, x4)

- **mac1:** gofmt is clean. `go vet` passes for `./cmd/almapack`, `./internal/nupdate` and `./internal/sidecar`, including with `GOOS=linux` and `GOOS=windows`. `go test` passes for the same three packages.
- **mac1, darwin/arm64:** `almapack -repo <origin-6d3b9ae4 checkout> -target darwin/arm64 -skip-feed -sign-dry-run`:
  - All 8 server patches applied, and the server built.
  - CalTool, SimTool and HapticTool were built from source, are universal, and are staged in `alma-server/resources`. The `alma-server/caltool/CalTool.app` link resolves.
  - 23 items inherit the entitlements. `Info.plist` has `NSLocalNetworkUsageDescription`.
  - `codesign --verify --deep --strict` passes on the ad hoc signed app.
- **mac1, sign dry run with fake env values:** the darwin plan (codesign, notarytool, stapler, dmg) and the windows plan (signtool dual pass, osslsigncode) print with secrets redacted.
  - `-require-signing` without credentials fails.
  - An identity that is not in the keychain fails.
- **WSL `ubuntu-wsl`:**
  - `X4_SIGNTOOL=1 go test -run TestX4WinSignReal` passes with osslsigncode 2.8 and a throwaway certificate: two signatures (sha1, plus a nested sha256) with DigiCert timestamps.
  - Linux packaging of a minimal repo (`-server-patches none -vendor none`) produced the AppImage, deb, rpm and zip, each with a blockmap. `native-linux.yml` lists all four.
  - The rpm is `alma 0.0.3 1 x86_64` and passes `rpmkeys --checksig`. It installs into an empty `--root`, where `/opt/alma/package-type` is `rpm`. The deb's `package-type` is `deb`.
  - Not confirmed: `--self-test` of that deb timed out. The minimal repo's server has no Linux `node_modules`, so this is expected.
- **windows-pc:** `signtool` could not be run end to end over SSH, because the session has no usable private-key store ("After Private Key filter, 0 certs were left").

## Verified (2026-11-06, z1)

Electron Alma 0.4.472 updated itself to native 0.5.0 through its own
electron-updater, on each OS, from a local feed. Nothing was published and
no real certificate was used. Each script cleans up after itself and checks
that nothing is left. The old app is `scripts/z1-electron-fixture`: appId
`com.yetone.alma`, productName Alma, with origin's `electron/auto-updater.ts`
and its helpers copied verbatim. Logs are in `z1-out/e2e/`.

- **macOS** (mac1, `scripts/z1-electron-takeover-mac.sh`):
  - Both apps were signed with one throwaway self-signed identity in a
    temporary keychain, which was deleted afterwards. The bundle sat in a
    temp `Applications` folder.
  - The old app seeded its state, downloaded `latest-mac.yml`'s zip and quit
    (install on quit). ShipIt replaced `Alma.app` with the native one:
    `com.yetone.alma` 0.5.0 (0.5.0), `alma://`, the same designated
    requirement, and `codesign --verify` passes.
  - Started with a sandbox HOME, the native app ran `alma-server` and
    imported the window state, localStorage, panel width and skipped
    version. It also removed `alma-updater`.
  - The real `~/Library/Application Support/alma` was untouched.
- **Windows** (windows-pc, `scripts/z1-electron-takeover-win.ps1`):
  - The old NSIS app was installed per-user (`/currentuser`, with the
    profile sandboxed). `quitAndInstall` ran the native installer silently
    with `--force-run`.
  - The uninstall entry is Alma 0.5.0 under the same GUID. Electron's files
    and `HKCU\Software\<guid>` are gone. `Alma.exe`, `Uninstall.exe` and
    `alma-server.exe` (0.5.0) are present.
  - The desktop and Start menu shortcuts point at `Alma.exe`, and `alma://`
    too. The native `Alma.exe` was running and served `/api/health` from
    the install folder.
  - The window state, localStorage (including a UTF-16 key), panel width and
    skipped version were imported. The login item was rewritten with the
    native argument.
  - Afterwards there was no key, shortcut, folder, Run value or firewall
    rule left, and the real `alma://` handler was restored.
- **Linux** (WSL `ubuntu-wsl`, `scripts/z1-electron-takeover-linux.sh`):
  - AppImage with `quitAndInstall`: the file was replaced by the native
    AppImage, which the updater started. It ran `alma-server` and imported
    the state.
  - AppImage, install on quit: the file was swapped, and the native app
    exited at once.
  - deb: Electron's deb (`/usr/bin/alma` -> alternatives -> `/opt/Alma`),
    then `dpkg -i` the native deb. The result is `alma` 0.5.0, with
    only the `/opt/Alma/alma` -> `/opt/alma/alma` link left in `/opt/Alma`,
    and `/usr/bin/alma` -> `/opt/alma/alma`, which runs `alma-server`.
    Purging it leaves nothing.
  - DebUpdater: the old app installed from its deb ran `quitAndInstall`.
    electron-updater called `pkexec --disable-internal-agent /bin/bash -c
    'dpkg -i … || apt-get install -f -y'`. The `pkexec` here was a stub that
    runs the command through passwordless `sudo -n`. The result matches the
    deb case above. The updater's `app.relaunch()` of `/opt/Alma/alma`
    started the native app (`alma-server` from `/opt/alma`), which imported
    the state.
- **rpm** (a throwaway `fedora:44` container through Docker Desktop,
  `scripts/z1-electron-takeover-rpm.sh`):
  - The old rpm is built in `ubuntu:24.04`, as in origin's CI. Fedora 44's
    rpmbuild rejects the spec from electron-builder's fpm.
  - `dnf install` of the native rpm over Electron's: `alma` 0.5.0,
    only the `/opt/Alma/alma` link left in `/opt/Alma`, no `alma` alternative, `/usr/bin/alma` ->
    `/opt/alma/alma`, which runs `alma-server`.
    - rpm runs the new `%post` before it erases the old files and runs the
      old `%postun`. That `%postun` removes `/usr/bin/alma`, and fpm's
      unowned directories stay behind. So the native rpm's `%posttrans`
      links `/usr/bin/alma` again and removes the empty directories in
      `/opt/Alma`.
    - rpm 6 refuses a package without a payload digest, so the rpm writer
      now writes PAYLOADDIGEST/ALGO/ALT.
  - RpmUpdater, with origin's `rpm-updater-patch.ts`: the updater ran
    `dnf -y install …/alma-updater/pending/alma-0.5.0-linux-x86_64.rpm`
    through a `pkexec` stub. The result is the same. As with DebUpdater, the
    relaunch started the native app, which imported the state.
  - `dnf remove alma` leaves nothing behind.
- k2's update scripts (`scripts/k2-update-e2e-linux.sh`, `-win.ps1`) use the
  current names and run without a repo, from the fixture's minirepo.
- **Not proven:**
  - ShipIt's relaunch after `quitAndInstall` on macOS. LaunchServices drops
    the sandbox environment, so only install on quit was run.
  - A Developer ID or Authenticode signature, notarization, and
    `publisherName`.
  - A real polkit prompt: `pkexec` was a stub in both the deb and rpm runs.
  - zypper (openSUSE), and a desktop's rpm/deb install through a GUI
    software center.
  - The real Electron app (origin's build) as the old app, and an HKLM
    (per-machine) Windows install.

## Verified (2026-11-06, fa6)

- `scripts/fa6-machine-takeover-win.ps1` on windows-pc (Windows 11): a
  fixture Electron app installed for all users (`C:\Program Files\AlmaFa6`,
  HKLM keys, a taskbar pin) is replaced by the native 0.5.0 installer, signed
  with a throwaway certificate:
  - Program Files, the HKLM keys and the all-users shortcuts are gone; the
    per-user entry, the Start menu, the desktop and the pin point at the
    native Alma.exe.
  - The shortcuts and the running process carry the AppUserModelID
    `com.yetone.alma` (`internal/app/fa6_aumid_windows.go`: the app stamps
    Electron-era and installer-made shortcuts at start, and sets its own).
  - Alma.exe, Uninstall.exe, the installer and `alma-server\runtime\alma-server.exe`
    are signed: almapack signs the bundled Node with the command that signs
    Alma.exe (`ALMA_WIN_SIGN_COMMAND`, or `-x4-win-sign` with `WIN_CSC_LINK`),
    since `z1PatchExe` strips Node's signature and mygo signs only its own
    files.
  - Open at login writes the Run value; the uninstaller removes it and its
    StartupApproved state (`customUnInstall`).
  - Afterwards: no install, keys, shortcuts, certificate or temp folder.
- `scripts/z1-electron-takeover-win.ps1` passes again with these changes.
- The `alma` command (`internal/sidecar/fa6_cli.go`, origin's
  installCliWrapper): `TestFa6CLIWrapperRuns` runs the generated `alma.cmd`
  with a real bun from a path with spaces; `TestFa6EnsureUserPath` adds and
  then restores the real HKCU PATH. The takeover scripts set
  `ALMA_FA6_NO_CLI=1` so the app they start leaves the account's PATH alone.

## Limitations

- There are no universal macOS builds: package arm64 and x64 separately.
  Both can share one feed.
- When cross packaging (`-target` ≠ host), `-node` must be a Node for the
  target, or use `-fetch-node`. Only prebuilt natives work, and nothing is load-checked.
- On Windows and Linux the bundled Node is whatever `-node`, `-fetch-node`
  or PATH gives. On macOS it is always Node 22 (`darwinNodeVersion` in
  `cmd/almapack/m12_macos12.go`): Node 23 and later are built for macOS
  13.5, and Alma runs on macOS 12. A `-fetch-node` of another major becomes
  `darwinNodeVersion`, and so does a `-node`/PATH Node of another major when
  it runs on this machine. A cross build tells npm the target Node
  (`npm_config_target`), so better-sqlite3's prebuilt is for ABI 127, not the
  ABI of the host's Node.
- **macOS 12 floor (m12).** mygo links the executable with
  `-macos=<minimumSystemVersion>`, because Go 1.27's linker writes 13.0
  otherwise. After the build, almapack reads every Mach-O's
  `LC_BUILD_VERSION`/`LC_VERSION_MIN_MACOSX` and fails if one needs a newer
  macOS than Info.plist's `LSMinimumSystemVersion` (`-check-macos-min
  Alma.app` runs only this check). The exceptions are listed in
  `m12LateBinaries`: they load only when their feature is used, and on an
  older macOS that feature says why:
  - Bun (13.0) handles code runs, previews, plugins and sherpa TTS
    (`electron/bunPath.ts`);
  - onnxruntime (13.3) handles local embedding models
    (`localEmbeddingUnsupportedReason`);
  - whisper.node (15.0) handles speech input;
  - sqlite-vec (13.0/14.0) handles memory vector search, which is turned off
    when it does not load;
  - font-list's helpers (13.1/15.0) fall back to `system_profiler`;
  - the Computer Use helper (13.0) is refused by `internal/asdaemon` before
    it spawns.
- Delta updates: `almapack release` writes `<artifact>.blockmap`
  (content-defined chunks, SHA-256 each) next to every zip, dmg, installer
  and AppImage. The updater keeps the installed
  zip in `{cache}/alma-native-updater` (pre-warmed from the feed 60s after
  start) and fetches only the changed blocks by HTTP Range, falling back to
  the full zip when the base, the blockmap or Range support is missing, or
  the patched zip fails its sha512.
- Windows: an NSIS install updates through the next installer (above); a
  zip-extracted folder updates by the directory swap, which assumes a
  per-user location.
- `/api/update` is native-backed only on a server with
  `electron/update-native-host.ts` (main since 57fd8091); an older server keeps answering
  from electron-updater (`unsupported` in a headless server).
- An Electron install for all users (HKLM, Program Files) is taken over
  (fa6, `cmd/almapack/fa6_win.go`): the installer asks for elevation once,
  runs Electron's uninstaller `/S /allusers`, and installs per-user, moving
  the taskbar pin and the all-users desktop shortcut to the new Alma.exe. A
  declined UAC prompt stops the install and leaves Electron as it was. That
  declined branch has not been seen: the ssh session on windows-pc is
  already elevated, so `runas` shows no prompt there.
- The Electron → native switch downloads the whole installer. electron-updater
  diffs the new installer's blockmap against its cached old installer, but
  the two are solid LZMA NSIS archives of different file sets (app.asar +
  Electron vs Alma.exe + alma-server), so almost no block matches and it
  falls back to the full file, as it does for any failed differential. Native
  → native updates are differential (above).
- The deb and rpm are named `alma` and install in `/opt/alma`, as
  Electron's do: one replaces the other. The rpm's dependencies come from
  ELF sonames, not from a distro's package names.
- `alma-macos-window.node` is not shipped (the native app has its own
  window chrome); `Alma Computer Use.app` is shipped only when the repo has
  it built.
- The bundled CLI wrapper: every start writes `~/.local/bin/alma`
  (macOS, Linux; the AppImage guard included) or
  `%LOCALAPPDATA%\Alma\bin\alma.cmd` plus that folder on the user's PATH,
  pointed at the bundle's bun and `resources/cli/alma`, as Electron did. A
  development build (no bundled CLI) writes none. Windows also gets
  `alma.exe` (`cmd/almaexe`, packaged as `resources/cli/bin/alma.exe`) with
  `alma.target` beside it: shells take it before `alma.cmd`, which cuts a
  message at its first line break.
- Never run with real credentials: Developer ID signing and notarization
  (`ALMA_MAC_SIGN_IDENTITY` + `APPLE_*`), Authenticode
  (`WIN_CSC_LINK`, `ALMA_WIN_SIGN_COMMAND`, and the updater's same-signer installer check
  against a signed app), and a real `-publish` upload to updates.alma.now.
- x64 mac builds are cross built and arch-checked on an arm64 Mac; mac1 has
  no Rosetta, so none has been run.
