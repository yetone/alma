# Alma for iPhone (native)

A SwiftUI rewrite of the phone app. v1 is a thin client: the phone drives
your Mac over the relay (or the local network), and every message, model
and setting comes from the Mac's Alma. There is no in-app local mode.

## Layout

```
ios-native/
  project.yml            XcodeGen spec (the .xcodeproj is generated, not committed)
  Alma/
    App/                 AlmaApp entry, AppModel (session, threads, models), RootView
    Pairing/             PairingLink parser, PairingView (QR / paste), QRScannerView
    Relay/               RelayCrypto (E2E envelope) + RelayTunnel (relay WebSocket)
    Networking/          Backend (direct or tunnelled transport), AlmaAPI (REST), ThreadSocket (/ws/threads)
    Threads/             ThreadsView: list, search, swipe actions, connection banner
    Chat/                ThreadModel + ThreadLedger + DeltaAccumulator (stream state),
                         ChatView, MessageRow, ComposerView, ModelPickerView
    Markdown/            Streaming-aware Markdown (MarkdownUI) + Highlightr code blocks
    Settings/            SettingsView
    Agents/              herdr coding agents on the Mac: list, chat transcript, screen, prompts
    Design/              Theme tokens (accent, surfaces, radii, spacing)
    Support/             JSONValue, Keychain, Haptics, RemoteImage
    Resources/           Assets (icon, accent, launch background)
```

State rules mirror the desktop `threadStateLedger`: live WebSocket writes
are tracked in `ThreadLedger`, and a REST snapshot may only drop a message
when it was requested after that message's last live write.

## Toolchain

- Xcode 26 / Swift 6 (strict concurrency), iOS 17+
- [XcodeGen](https://github.com/yonaskolb/XcodeGen): `brew install xcodegen`
- SwiftPM dependencies (resolved by Xcode): swift-markdown-ui, Highlightr

```sh
cd ios-native
xcodegen generate        # writes Alma.xcodeproj
open Alma.xcodeproj
```

## Build folders and the compile cache

For a command-line Debug build, run `scripts/xcodebuild-debug.sh` in place of
`xcodebuild`. It takes the same arguments and returns the same exit status.

- **One build folder for each worktree:** `ios-native/DerivedData` (git ignores
  it). Set `DD=<folder>` or `-derivedDataPath` to use another one. Two builds
  that run at the same time need two folders, also in one worktree. Do not give
  two worktrees the same folder.
- **One compile cache for all worktrees** of a macOS user:
  `~/Library/Developer/Xcode/DerivedData/CompilationCache.noindex`
  (`Config/Debug.xcconfig`). The first build in a new worktree takes compiled results
  from it. It still resolves packages, links, signs and copies resources.
- **Paths:** compiled code records the DerivedData folder as `/^dd` and the
  worktree root as `/^wt`, so another folder name or place also hits, including
  one under `/tmp`. Compiler errors show real paths. The schemes load
  `scripts/lldbinit`, so breakpoints resolve; in a terminal LLDB, run
  `command source ios-native/scripts/lldbinit`. At run time `#filePath` is
  `/^wt/…`: a test that reads a file uses `URL(sourcePath: #filePath)`. A
  failed assertion also reports the `/^wt/…` path.
- **Measure:** add `-showBuildTimingSummary` and read `CompilationCacheMetrics`
  at the end of the log. `COMPILATION_CACHE_ENABLE_DIAGNOSTIC_REMARKS=YES`
  lists each hit and miss.
- **Limits:** keep the worktree itself out of `/tmp` (not checked there). A
  build folder that is your own symbolic link outside `/tmp` is not checked
  either. A build from the Xcode window uses Xcode's own folder for each
  project path, and Swift packages do not get these settings there. Xcode 26
  builds without the cache. Each worktree resolves its own package versions, so
  a new package release causes misses. After a change to `Config/Debug.xcconfig`,
  an existing build folder can reuse old modules and miss: delete it once.
- **Cost:** after you add or remove a declaration, the next build in the same
  worktree recompiles the whole Swift module, which takes longer than without
  the cache. A change inside a function body stays incremental.

## Dev loop against a local Alma

Run a hidden dev instance of the desktop app (never the one you use):

```sh
env -u ELECTRON_RUN_AS_NODE ALMA_START_HIDDEN=1 ALMA_USER_DATA_DIR=/tmp/alma-native pnpm dev
```

It picks the first free port from 23001 upward; check `/api/health` on
23001..23005 to find it. Add a mock provider so no real model is billed:

```sh
curl -s -X POST http://127.0.0.1:$PORT/api/providers -H 'content-type: application/json' \
  -d '{"name":"MockLLM","type":"custom","apiFormat":"openai-chat","baseURL":"http://127.0.0.1:18901/v1","apiKey":"x","enabled":true}'
```

(`type: custom` + `apiFormat: openai-chat`; the field is `baseURL`.)

Debug builds honour a few environment variables so the simulator can be
driven headlessly (pass them as `SIMCTL_CHILD_<NAME>` to `simctl launch`):

| Variable | Effect |
| --- | --- |
| `ALMA_DEV_BASE_URL` | Auto-pair with a plaintext backend, e.g. `http://127.0.0.1:23002` |
| `ALMA_DEV_OPEN_THREAD` | Push this thread id on launch |
| `ALMA_DEV_SCREEN` | `settings` opens the Settings sheet, `models` opens the model picker |

Headless build + screenshot:

```sh
U=$(xcrun simctl list devices available | grep -m1 'iPhone 17 Pro' | grep -oE '[0-9A-F-]{36}')
xcrun simctl boot $U
scripts/xcodebuild-debug.sh -project Alma.xcodeproj -scheme Alma -configuration Debug \
  -destination "platform=iOS Simulator,id=$U" CODE_SIGNING_ALLOWED=NO \
  -skipPackagePluginValidation -skipMacroValidation build
xcrun simctl install $U DerivedData/Build/Products/Debug-iphonesimulator/Alma.app
SIMCTL_CHILD_ALMA_DEV_BASE_URL=http://127.0.0.1:23002 xcrun simctl launch $U me.yetone.alma
xcrun simctl io $U screenshot shot.png
xcrun simctl ui $U appearance dark   # or light
```

## Release

Release config uses manual signing (`Apple Distribution`, profile
`Alma App Store`, team `LY7MVTUDZG`) and bundle id `me.yetone.alma`, the
same App Store Connect app ("Alma Agent", 6814075305) the Capacitor build
shipped under. Bump `MARKETING_VERSION` / `CURRENT_PROJECT_VERSION` in
`project.yml`, regenerate, then archive and upload with `altool`/ASC API.
