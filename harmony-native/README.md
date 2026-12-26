# Alma for HarmonyOS NEXT (native)

An ArkTS / ArkUI native client for HarmonyOS NEXT phones and tablets, modeled
on `ios-native/`. It is a thin client: the device pairs with Alma on your
computer, and every thread, message, model and setting comes from that
computer. There is no local mode and no React/Web UI involved.

## Status

The project targets HarmonyOS NEXT API 12
(`compatibleSdkVersion: "5.0.0(12)"`, Stage model, strict ArkTS) and has no
third-party ohpm dependencies.

**Build and runtime verified:** built with the locally installed DevEco
Studio 26.0.1 toolchain (API 26 SDK, hvigor 6.26.22) without ArkTS compiler
errors. The debug build produced
`entry/build/default/outputs/default/entry-default-unsigned.hap` (~1.6 MB).
The HAP was installed and run on the local Mate 90 Pro emulator (API 26) via
`hdc install -r` against isolated Alma test servers (ports 23101/23102) with
a local mock OpenAI provider. Verified flows: direct HTTP/WS pairing (cold
deep link, `onNewWant` deep link, pasted link, invalid link notice), multiple
computers with independent device identities, thread list search / favorite /
rename / delete, streaming chat with Markdown and code blocks, auto-follow
while near the bottom, Stop, Queue / Steer / Send now / remove, reply, edit,
retry, response version paging, reactions, message delete, model and chat
options sheets, light/dark/system appearance including system bar colors,
offline failure banners with Retry / Edit / Discard, and recovery after the
backend comes back.

Not verified: physical-device install (the HAP has no `signingConfigs`, so a
real phone needs signing in DevEco Studio), QR scanning with a real camera,
the `403 device_revoked` flow, and the encrypted E2E relay against a live
relay server (the tunnel compiles and shares the transport code, but no relay
server was available during testing; direct pairings are verified).

## Build and run

1. Install DevEco Studio 5.0 or newer with the HarmonyOS NEXT API 12 SDK.
2. Open the `harmony-native/` directory in DevEco Studio and let it sync
   (hvigor).
3. Configure signing for a physical device: **File → Project Structure →
   Signing Configs** and enable automatic signing with your Huawei developer
   account, or add your own `signingConfigs` to `build-profile.json5`. The
   bundle id is `now.alma.harmony` (`AppScope/app.json5`) — change it if you
   need a different one. The local emulator accepted the unsigned debug HAP
   through `hdc install -r` without a signing config.
4. Select a HarmonyOS NEXT phone or emulator (API 12+) with developer mode /
   USB debugging enabled, and run the `entry` module. From the IDE use
   **Build → Build Hap(s)/APP(s)** to produce a `.hap`. From the command line
   (with the emulator running and connected through `hdc`):

   ```
   "C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe" list targets
   "C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe" -t 127.0.0.1:5555 install -r entry\build\default\outputs\default\entry-default-unsigned.hap
   "C:\Program Files\Huawei\DevEco Studio\sdk\default\openharmony\toolchains\hdc.exe" -t 127.0.0.1:5555 shell "aa start -a EntryAbility -b now.alma.harmony"
   ```

   When pairing directly to a backend on the development computer, reverse
   the port into the emulator first so the pairing target `http://127.0.0.1:<port>`
   reaches the host backend, for example
   `hdc -t 127.0.0.1:5555 rport tcp:23101 tcp:23101`.
5. For a CLI build, point `DEVECO_SDK_HOME` at the installed `sdk` folder and
   use the hvigor bundled with DevEco Studio (no project wrapper needed):

   ```
   set DEVECO_SDK_HOME=C:\Program Files\Huawei\DevEco Studio\sdk
   "C:\Program Files\Huawei\DevEco Studio\tools\ohpm\bin\ohpm.bat" install --all
   "C:\Program Files\Huawei\DevEco Studio\tools\hvigor\bin\hvigorw.bat" assembleHap --mode module -p product=default -p module=entry@default -p buildMode=debug --no-daemon
   ```

   The output is `entry/build/default/outputs/default/entry-default-unsigned.hap`
   until signing is configured. `oh_modules/`, `.hvigor/` and `build/` are
   generated and ignored by git.

   The `ohpm install` step is optional: the project has no third-party ohpm
   dependencies, and the build works without `oh_modules/`.

Deep links (`alma://connect?...`) are registered in
`entry/src/main/module.json5` (`ohos.want.action.viewData` +
`entity.system.browsable`, scheme `alma`, host `connect`). `EntryAbility`
forwards `want.uri` from both `onCreate` and `onNewWant` to
`AppModel.openLink`.

The Scan Kit QR scanner needs the `ohos.permission.CAMERA` runtime permission,
which is requested on first scan; if it is denied or Scan Kit is unavailable,
the pairing link can still be pasted manually.

## Pairing and local development

On the computer, open Alma → **Settings → Remote Access** and show the pairing
QR code. On the phone, either scan it or paste the `alma://connect?...` link.

- `u` is the backend target. An `https://` relay target with `e2e=1` and `k`
  (pairing code) uses the encrypted relay tunnel. A plain `http://` target
  (for example `http://<Mac LAN IP>:23001`) uses the direct backend for local
  testing.
- Pairings are stored per Mac; each pairing gets its own device id
  (`x-alma-device` header), derived from the target and code so the same Mac
  reused across links keeps the same identity.
- Switching computers, forgetting a computer, and adding another computer all
  live in Settings / the Devices sheet.

### WebSocket origin on HarmonyOS

Alma's server origin guard rejects WebSockets whose `Origin` does not match
the address and port being served. HarmonyOS `@kit.NetworkKit` WebSocket
(Lws) otherwise sends a bare `Origin: http://127.0.0.1` without the port, and
setting an explicit `origin` header creates duplicate Origin headers instead
of replacing it (both are rejected with 403). `DirectSocket` and the relay
`WsConn` therefore set no custom `origin` header and pass
`supportOriginPort: true` in `WebSocketRequestOptions`, which makes Lws send
a single port-qualified Origin. The direct `/ws/threads` upgrade was verified
on the API 26 emulator; the relay handshake was only compiled.

For a local development backend, follow the `ios-native/README.md` recipe
(hidden dev instance with `ALMA_START_HIDDEN=1` and a mock provider) and pair
against the dev port (23001–23005).

## Layout

```
harmony-native/
  AppScope/app.json5               bundle now.alma.harmony, version 0.4.0
  build-profile.json5              API 12 product, strict mode
  hvigor/hvigor-config.json5       hvigor config
  entry/build-profile.json5        entry module build config
  entry/src/main/module.json5      EntryAbility, permissions, deep-link skill
  entry/src/main/resources/        strings, colors, icons, main_pages
  entry/src/main/ets/
    entryability/EntryAbility.ets  store init, deep links, theme sync, window
    pages/Index.ets                root state switch: pairing/settings/chat/threads
    core/
      Bytes.ets                    UTF-8, base64url, SHA-256, HMAC, HKDF
      Crypto.ets                   P-256 ECDH, HKDF session keys, AES-256-GCM stream
      InnerFrame.ets               E2E inner frame encode/decode (JSON + binary)
      RelayTunnel.ets              relay WebSocket, handshake, tunneled HTTP/WS
      Backend.ets                  DirectBackend, RelayBackend, HTTP/WS transport
      AlmaAPI.ets                  REST client (threads, messages, models, settings)
      ThreadSocket.ets             /ws/threads WebSocket protocol
      Models.ets                   thread/message/part/model/workspace JSON models
      ThreadLedger.ets             desktop thread-state ledger + RowKeys.keyed
      DeltaAccumulator.ets         live delta accumulation and gap resync
      Support.ets                  outbox, retry status, stream/fetch pacers
      ThreadModel.ets              per-thread state machine (load, send, stream, queue)
      Pairing.ets                  pairing links, pairing store, device identity
      Store.ets                    preferences-backed KV (alma preferences file)
      Json.ets                     custom JSON parser/writer
      Errors.ets                   relay/API error types
      AppModel.ets                 app session: pairings, backend, threads, models
    ui/
      Theme.ets                    light/dark palette, spacing, time/token format
      MarkdownText.ets             headings, code, lists, quotes, inline spans
      PairingView.ets              scan QR / paste link, camera permission
      ThreadsView.ets              chat list, search, actions, Mac sheet
      ChatView.ets                 chat timeline, composer, model/effort/speed sheets
      MessageRow.ets               one message row + parts + message actions
      SettingsView.ets             connection, appearance, computers, add, about
```

## Architecture

### Layers

`ui/` → `AppModel` (singleton session state + listeners) → `ThreadModel` (one
per open thread, implements `ThreadHost`) → `AlmaAPI` REST / `ThreadSocket`
`/ws/threads` → `Backend` (`DirectBackend` for HTTP/WS or `RelayBackend` over
`RelayTunnel`).

`EntryAbility` initializes `Store` (preferences) before `AppModel.shared()`,
forwards deep links, syncs the system dark/light mode, and calls
`AppModel.resume()` on foreground. Navigation is a single `Index` page that
switches between pairing, settings, chat and thread list based on `AppModel`
state; views subscribe to `AppModel.tick` in `aboutToAppear` / unsubscribe in
`aboutToDisappear`.

### E2E relay tunnel

For an E2E pairing link (`u` = relay URL, `e2e=1`, `k` = pairing code):

- The phone derives a routing token from the code (HKDF-SHA256) and opens the
  relay WebSocket with the `x-alma-device` device id.
- The tunnel performs the relay handshake (including pairing-replaced proof
  handling), then a P-256 ECDH key exchange with a transcript containing both
  public keys and nonces, hashed with SHA-256.
- HKDF-SHA256 derives `c2s` / `s2c` AES-256-GCM keys and initiator/responder
  confirmation keys; the pair of direction keys is bound to the pairing code
  as salt.
- Each direction is an `AeadStream`: 12-byte nonce carrying a big-endian
  counter, AES-256-GCM with empty AAD, 16-byte tag; replay protection uses a
  1024-entry sliding window. Out-of-order frames are rejected on the ordered
  channel.
- Plaintext is an inner frame: JSON text frames, or binary frames with a
  5-byte header (`0` + big-endian header length) followed by a JSON header
  and raw payload (large bodies/WebSocket messages). Compressed (`z: 1`)
  frames are explicitly rejected in this version instead of being silently
  misread.
- `RelayBackend` multiplexes HTTP requests and WebSocket channels over the
  single encrypted tunnel; `AlmaAPI` and `ThreadSocket` are transport-agnostic.

### Thread state (P0 ledger rules)

The Swift/Kotlin/desktop ledger rules are ported into `ThreadLedger.ets`,
`DeltaAccumulator.ets` and `ThreadModel.ets`:

- Live WebSocket writes are tracked in the ledger; a REST snapshot fetched
  with ticket `requestedAt` may only remove messages whose last live write is
  provably older than the request. Everything else merges.
- Live deltas (text, reasoning, tool state/output, metadata, part
  add/update/done) accumulate into message copies; gaps trigger a targeted
  re-fetch/resync.
- Optimistic sends use `optimistic-...` ids, survive reconnects via the send
  outbox, settle against server snapshots (`optimisticId`), are auto-resent
  only within the safe settle policy, and otherwise surface "Not delivered"
  with Retry / Edit / Discard.
- UI row identity uses `RowKeys.keyed(messages)`: key is
  `metadata.optimisticId ?? id`, falling back to `id` then `id#index` on
  collisions. `ChatView` wraps rows in stable `MessageRowState` objects keyed
  by thread/draft tag + row id so an optimistic bubble keeps its UI identity
  when the server message replaces it.
- `MessageRow` subscribes through an observed `rev` counter and `ChatView`
  recomputes a lightweight message signature on each state tick, so in-place
  streaming mutations (parts/text/tool output), reaction changes and version
  metadata updates repaint without losing row state.
- Compaction summaries and system messages are hidden; compaction indicators
  render as a compact card, matching iOS. `sendKey`/ledger ordering and
  message version switching (`switchVersion`) match the desktop contract.

### Theme and rendering

`Theme.palette(dark)` holds light/dark palettes; the appearance preference
(`system` / `light` / `dark`) is stored in preferences and `system` follows
`EntryAbility.onConfigurationUpdate` via `ConfigurationConstant.ColorMode`.
`EntryAbility` also sets the window's status/navigation bar background and
content colors from the effective theme (`setWindowSystemBarProperties`), and
the root `Index` stack expands its background into the bottom system area
(`expandSafeArea`), so dark mode has no white system bands. Markdown is rendered by a small custom parser/renderer (`MarkdownText.ets`):
ATX headings, fenced code blocks (with language label), pipe tables as
preformatted blocks, blockquotes, horizontal rules, bullet/numbered lists,
paragraphs, and inline bold/italic/code/link spans. Tables are not laid out
as cells, and Markdown images are not fetched.

## Supported features

- Pairing: QR scan (Scan Kit, camera permission), paste `alma://connect?...`,
  deep-link handling on cold start and while running, pairing error notices.
- Multiple computers: saved pairings, active computer switching, add computer
  (QR or link), forget computer with confirmation, per-Mac device identity.
- Connection state: connecting/online/offline/not-paired status, retry button,
  foreground resume/reconnect, device-revoked detection, bootstrap retries.
- Thread list: server-side list with delta/ETag refresh, search by title/
  model, favorites star and toggle, rename, delete with confirmation,
  working indicator, new chat, load/empty/offline states.
- Chat: streaming assistant text and reasoning, collapsible reasoning with
  duration, tool cards (name, running/done/failed, completion result,
  streaming stdout/stderr, input/output expansion), file chips and inline
  `data:image/...` display, message reactions (display + quick picker),
  response version paging, copy, reply/reply banner, edit user message,
  retry message/last response, delete message, per-message timestamps/
  actions, optimistic "Sending…"/"Not delivered" states.
- Composer: multiline text, send, stop, steer while generating, queue
  messages (Send now / remove), retry-with-countdown status, editing banner,
  reply banner, unsent Retry/Edit/Discard actions, stopped-steer notice,
  compaction running/result/error notice.
- Model controls: model picker, reasoning effort picker, response speed
  picker (standard/fast/ultrafast where supported), workspace/project picker,
  context usage fetch + percentage/tokens, compact context action.
- Thread actions in chat: rename, retry last response, delete chat.
- Settings: connection summary and reconnect, appearance system/light/dark,
  computers list with active/switch/forget, add computer (QR/paste), version
  and E2E note, general/pairing notice dismissal.
- Navigation: pairing → thread list → chat; settings; hardware/system theme
  changes; app state kept in `AppModel` across views.

## Not ported from ios-native yet

This is a first-pass core client; these iOS features/optimizations are
intentionally skipped and can be added later:

- Agents / herdr coding-agent screens, prompts, file browser, workspace
  artifacts, remote terminal, and desktop/screen streaming (WebRTC / remote
  desktop).
- Voice notes: recording, playback, dictation, transcription (voice-note
  metadata is displayed as a label if present, but no recording/playback).
- Photo/file attachment picking from the device, upload/annotations, camera
  capture, and full-screen image lightbox/zoom; the composer currently sends
  text only.
- Remote image fetching through the backend for Mac-local or `localhost`
  URLs, image caching/disk cache, video/file open/download cards, and
  Markdown image rendering. Only `data:image/...` part URLs are drawn
  directly; non-data file parts render as chips.
- Push notifications / APNs-equivalent remote pushes, widgets, Live
  Activities-style ongoing notifications, share sheet/import/export, live
  translation, bots/rooms/personal agents, GTD/projects parity beyond the
  workspace picker, audio/haptics polish.
- Transport extras: E2E gzip frames, iOS link probes/tailnet/RTC upgrades,
  automatic LAN-vs-relay route selection (direct `http://` pairing links do
  work), background socket pause/resume timers, and cross-restart disk caches
  for messages/images.
- Secure secret storage parity: the pairing code and device id are stored in
  the app's preferences (`alma` preferences file) rather than an encrypted
  keystore; for production, consider moving the pairing code to HarmonyOS
  Asset Store Kit / secure storage.
- Full parity of iOS Markdown rendering (highlighted code, table cell
  layout, link previews); chat auto-follows streaming output while the user
  stays near the bottom and pauses when scrolled away.
- Verification gaps: E2E relay end-to-end against a live relay, real-camera
  QR scanning, physical-device signing/install, `403 device_revoked` handling,
  and large-attachment/upload paths were not exercised on the emulator.
