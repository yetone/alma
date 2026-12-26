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
`entry/build/default/outputs/default/entry-default-unsigned.hap` (~2.0 MB).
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

Ported iOS features verified on the emulator: full Markdown rendering
(headings, inline formatting, links/autolinks opening the in-app browser,
blockquotes, lists, syntax-highlighted fenced code with Copy, pipe tables with
wrapped/aligned cells, horizontal scrolling and an Expand bar, inline `data:`
and remote images), the full-screen table viewer (sticky header, vertical and
horizontal scrolling, Copy Markdown / Copy TSV menu with Copied feedback,
close via × or system Back), the in-app browser (ArkWeb page loading with a
progress line, floating Close / Back / Forward / More controls, Reload / Copy
Link / Open in Browser menu, an error overlay with Retry and Open in Browser
after a main-frame failure, non-web schemes handed to the system while the
page stays put, close via × or system Back), remote image fetching through
the backend, the full-screen image
lightbox (pinch / double-tap zoom, pan, close), the composer attachment menu
(Photos, Take Photo, Choose File, Paste Image) with a document picker upload,
attachment chips, sending a message with a file, the file card opening the
system viewer, empty-clipboard and unavailable-camera alerts, local reply
notifications with plain-text previews and tap-to-thread routing, the
Settings notifications card, Asset Store Kit storage/retrieval of
per-Mac device identities, and voice messages: the microphone permission
prompt, tap-to-record composer strip with red dot, live waveform bars,
elapsed clock, Cancel and Send, a 120 s auto-stop limit, voice-only and
voice-plus-text sends, AAC `.m4a` upload through `POST /api/voice-notes`, the
optimistic voice capsule with "Sending…" / "Not delivered" and Retry /
Edit / Discard, outbox restore after app restart, a server voice capsule
rendered from `metadata.voice` (play/pause button, waveform bars, duration
clock), playback of a valid server clip with backend fetch and local cache,
pause, seek by tapping the waveform and completion, cancel/background/thread
switch cleanup of recordings, and silent recovery when a clip cannot be
played.

Not verified: physical-device install (the HAP has no `signingConfigs`, so a
real phone needs signing in DevEco Studio), QR scanning with a real camera,
successful camera capture and gallery photo selection (the emulator has no
camera and an empty gallery; their error handling was verified), clipboard
image paste success (only the empty-clipboard path was exercised), remote
image disk-cache offline reuse and 500 MB eviction (implemented but not
exercised offline), the clipboard contents copied by the table/browser
menus (only the Copied feedback was verified, not pasting them back), the
Open in Browser and `mailto:` handoff to another app, the Asset Store
unavailable/preferences-fallback path
(Asset Store worked on the emulator), the `403 device_revoked` flow, and the
encrypted E2E relay against a live relay server (the tunnel compiles and
shares the transport code, but no relay server was available during testing;
direct pairings are verified). Voice capture on the emulator is limited by
its missing host microphone (`express_mic` fails to open a capture device),
so recordings there are silent M4A files with no audio track; real-device
microphone capture and audible playback have not been tested, nor have the
microphone permission denial path, the server `404` voice fallback for
older backends, attachment-plus-voice combined sends, or waiting out the
full 120 s auto-stop.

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
the pairing link can still be pasted manually. Voice messages need
`ohos.permission.MICROPHONE` (reason `microphone_reason`), requested at
runtime the first time the Mic button is tapped; if denied, an alert explains
that recording cannot start. Reply notifications are requested at runtime
through NotificationKit (`requestEnableNotification`), so no notification
permission is declared in the manifest. Photo, document and camera picking
use the system pickers, and Asset Store Kit needs no extra permission;
`module.json5` requests only `ohos.permission.INTERNET`,
`ohos.permission.CAMERA` and `ohos.permission.MICROPHONE`.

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
      SecureStore.ets              Asset Store secrets with preferences fallback
      Attachments.ets              photo/file/camera/clipboard picking + image resize
      VoiceNotes.ets               voice recording/cache files, relocating, pruning
      VoiceRecorder.ets            AVRecorder m4a capture, live levels, 120 s limit
      VoicePlayer.ets              shared AVPlayer voice capsule playback/seek
      DiskCache.ets                500 MB LRU disk cache for remote file bytes
      RemoteImages.ets             backend/direct image fetch, decode, coalescing
      LocalNotify.ets              local reply notifications + tap routing
      Store.ets                    preferences-backed KV (non-secret app state)
      Json.ets                     custom JSON parser/writer
      Errors.ets                   relay/API error types
      AppModel.ets                 app session: pairings, backend, threads, models,
                                   notifications, lightbox, table viewer, browser,
                                   foreground lifecycle
    ui/
      Theme.ets                    light/dark palette, spacing, time/token format
      MarkdownText.ets             full Markdown parser/renderer (code, tables, images)
      Highlighter.ets              syntax highlighting for fenced code languages
      RemoteImage.ets              async image component with retry + lightbox tap
      ImageViewer.ets              full-screen zoom/pan lightbox
      TableViewer.ets              full-screen Markdown table viewer with Copy menu
      InAppBrowser.ets             ArkWeb in-app browser with progress + controls
      FileCard.ets                 file attachment card, tap opens system viewer
      VoiceCapsule.ets             play/pause voice capsule, waveform bars, clock
      PairingView.ets              scan QR / paste link, camera permission
      ThreadsView.ets              chat list, search, actions, Mac sheet
      ChatView.ets                 chat timeline, composer, attachments, recording
      MessageRow.ets               one message row + parts, voice capsule, actions
      SettingsView.ets             connection, appearance, notifications, computers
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

### Theme, Markdown and images

`Theme.palette(dark)` holds light/dark palettes; the appearance preference
(`system` / `light` / `dark`) is stored in preferences and `system` follows
`EntryAbility.onConfigurationUpdate` via `ConfigurationConstant.ColorMode`.
`EntryAbility` also sets the window's status/navigation bar background and
content colors from the effective theme (`setWindowSystemBarProperties`), and
the root `Index` stack expands its background into the bottom system area
(`expandSafeArea`), so dark mode has no white system bands.

`MarkdownText.ets` is a custom parser/renderer covering ATX headings,
horizontal rules, blockquotes, bullet/numbered lists, fenced code blocks
(```/~~~) with language labels and a Copy button, and pipe tables. Fenced
code is syntax highlighted by `Highlighter.ets` for common C-like, scripting,
shell, SQL, JSON/YAML/XML/HTML/CSS, diff and Markdown languages. Tables
support escaped pipes and alignment; cells wrap to computed column widths and
the table scrolls horizontally when wider than the bubble. Each inline table
carries a header bar with its `columns × rows` dimensions (header included)
and an **Expand** button that opens `TableViewer.ets` full screen: sticky
header row, vertically scrolling body, synchronized horizontal scrolling,
alternating row backgrounds, and a **Copy** menu with Copy Markdown and Copy
TSV (inline formatting stripped, tabs/newlines sanitized) plus close via × or
system Back. Inline spans cover bold, italic, strikethrough, inline code,
links, autolinks and bare URLs; `http`/`https` links open in the in-app
browser overlay (`InAppBrowser.ets`) and `mailto` links go through the system
(`ctx.openLink`); if the browser overlay cannot open the link, `http`/`https`
fall back to `ctx.openLink`.

`InAppBrowser.ets` hosts an ArkWeb `Web` component with JavaScript and DOM
storage enabled, a 2 px loading progress line, and floating circular controls
at the bottom: Close, Back / Forward when history allows, and a More menu
with Reload, Copy Link and Open in Browser. Main-frame load errors show a
"Couldn't load this page" overlay with the error string, Retry and Open in
Browser. Requests for non-web schemes (`mailto:`, `tel:`, custom schemes) are
intercepted with `onLoadIntercept` and handed to `ctx.openLink`; the page
stays where it was. Close via × or system Back dismisses the overlay. Both
overlays sit above the chat in `Index.ets` (table zIndex 11, browser 12) and
system Back closes browser, then table, then lightbox.

Markdown images and image attachments render through `RemoteImage`, which
decodes `data:` URLs locally or loads bytes through `AlmaAPI.imageBytes`
(backend/localhost image routes go through the 500 MB `DiskCache` LRU under
`cache/RemoteFiles`, keyed by scope, path and version; external URLs are
fetched directly), coalesces in-flight loads, and retries transient failures.
Tapping a rendered image opens the full-screen `ImageViewer`: pinch zoom
(1×–4×), double-tap 2.5× toggle, pan with clamping, Retry on failure, and
close via × or system Back. Non-image file parts render as a `FileCard`;
tapping fetches or decodes the bytes, writes a sanitized copy under
`files/opened/`, and launches the system viewer through
`ohos.want.action.viewData` with read URI permission.

### Attachments, secure storage and notifications

`Attachments.ets` backs the composer attachment menu: Photos
(`PhotoViewPicker`, up to 4 per pick), Take Photo (`CameraPicker`), Choose
File (`DocumentViewPicker`, up to 8) and Paste Image (system pasteboard).
Raster images are converted to JPEG at max 1600 px / quality 85, files are
capped at 20 MB, and up to 8 attachments can be queued. Sending or queueing
attachments requires a vision-capable model. Attachments travel as base64
data URLs in the outgoing message and stay attached to pending/queued/refill
state in memory; they are not persisted in the outbox across app restarts.

`VoiceRecorder.ets` is a singleton around `AVRecorder` (AAC in `.m4a`, mono
24 kHz, 32 kbps) with runtime microphone permission, a 50 ms ticker reading
`getAudioCapturerMaxAmplitude()` into normalized levels, and its own 120 s
limit timer. `VoiceNotes.ets` manages `files/voice-notes/rec-<uuid>.m4a`
recordings (relocating `file://` URLs by basename after container moves and
pruning old recordings) and `cache/VoiceNotes/clip-<hash>.<ext>` cached
server clips, seeded after upload so the echoed message needs no fetch.
`VoicePlayer.ets` is a single shared `AVPlayer` (`STREAM_USAGE_VOICE_MESSAGE`)
that resolves a local recording, a cached clip or bytes fetched through the
backend, guards stale async callbacks with generation counters, and exposes
phase/elapsed/progress to `VoiceCapsule`. The capsule only re-renders when
its clip becomes active or stops, not on every recorder tick; individual
waveform bar cells handle seek taps. `ThreadModel.send` uploads a local
recording through `AlmaAPI.uploadVoiceNote` (`POST /api/voice-notes`,
`content-type`, `x-alma-filename`) before generating, with short retries on
tunnel drops, and persists the voice note in the outbox for Retry and
restore; `MessageRow` renders `VoiceCapsule` above text parts for messages
whose `metadata.voice` parses as a `VoiceNote`.

`SecureStore` stores connect codes and per-Mac device identities in Asset
Store Kit (alias `alma.<key>`, `DEVICE_FIRST_UNLOCKED`, overwrite on
add/update); non-secret app state remains in the `alma` preferences file. If
Asset Store is unavailable it falls back to preferences, and migrates a
matching legacy preference value into Asset Store when available.

`LocalNotify` creates a social-communication slot and publishes BASIC_TEXT
reply or failure notifications when a generation ends while that thread is
not foreground, using a Markdown-stripped preview (up to 170 characters). The
notification's WantAgent reopens the app with `threadId`; opening the thread
cancels the notification, and a new generation for the same thread replaces
it. Notification permission is requested once after the first online
bootstrap and can be managed from Settings. Notifications are local to the
running app process: if HarmonyOS kills the app, no reply notification is
delivered (remote push through a relay or Mac is not implemented).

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
  streaming stdout/stderr, input/output expansion), Markdown rendering
  (headings, inline styles, links in the in-app browser, quotes, lists,
  highlighted code blocks with Copy, pipe tables with cell layout, horizontal
  scrolling and full-screen Expand viewer with Copy Markdown / Copy TSV,
  inline `data:`/remote images), file cards that open in the system viewer,
  in-app browser overlay with progress line, Back / Forward, Reload, Copy
  Link, Open in Browser, error overlay with Retry, and external-scheme
  handoff), message
  reactions (display + quick picker), response version paging, copy,
  reply/reply banner, edit user message, retry message/last response, delete
  message, per-message timestamps/actions, optimistic "Sending…" / "Not
  delivered" states.
- Composer: multiline text, send, stop, steer while generating, queue
  messages (Send now / remove), retry-with-countdown status, editing banner,
  reply banner, unsent Retry/Edit/Discard actions, stopped-steer notice,
  compaction running/result/error notice, attachment menu (Photos, Take
  Photo, Choose File, Paste Image) with preview chips, remove buttons, image
  downscaling/JPEG conversion, 20 MB per-file and 8-attachment limits,
  vision-model gating, and a Mic button that records a voice message while
  the composer shows the recording strip (live level bars, elapsed clock,
  Cancel, Send) or a starting/finishing spinner.
- Voice messages: tap-to-record standalone voice notes (AAC `.m4a`, mono
  24 kHz, 32 kbps, up to 120 s) with live peak levels sampled every 50 ms and
  reduced to at most 64 waveform points, minimum 200 ms length, recording
  canceled on background, thread switch or Back with its file removed; voice
  bubbles carry an optimistic capsule with a play button, waveform and
  duration clock; sending uploads the clip through `POST /api/voice-notes`
  and sends `metadata.voice = {url, mediaType, durationMs, waveform}` (an
  optional typed draft or queued attachments can accompany the voice);
  failed uploads keep the recording for Retry / Edit / Discard and survive
  app restart via the outbox; incoming or echoed server clips play through
  the backend path proxy (or a local file) with fetch, local caching under
  `cache/VoiceNotes`, pause/resume, seek by tapping the waveform, a single
  active clip at a time, and silent reset when a clip cannot be played.
  Older backends without `/api/voice-notes` fall back to a text message when
  words/files were typed, or show "This computer doesn't support voice
  messages." for voice-only sends.
- Images: backend-proxied remote image loading with a 500 MB LRU disk cache,
  external URL loading, inline image decoding, retry on transient failures,
  and a full-screen lightbox with pinch/double-tap zoom, pan and retry.
- Model controls: model picker, reasoning effort picker, response speed
  picker (standard/fast/ultrafast where supported), workspace/project picker,
  context usage fetch + percentage/tokens, compact context action.
- Thread actions in chat: rename, retry last response, delete chat.
- Settings: connection summary and reconnect, appearance system/light/dark,
  notifications permission/status/settings card, computers list with
  active/switch/forget, add computer (QR/paste), version and E2E note,
  general/pairing notice dismissal.
- Notifications: one-time runtime permission prompt, local reply/failure
  notifications while the app process is alive and the thread is not
  foreground, plain-text preview, tap-to-open-thread routing, cancellation
  on open/new generation, and notification settings shortcut.
- Secure storage: Asset Store Kit for connect codes and per-Mac device
  identities, legacy preference migration, and preferences fallback when
  Asset Store is unavailable.
- Navigation: pairing → thread list → chat; settings; hardware/system theme
  changes; app state kept in `AppModel` across views; lightbox, full-screen
  table viewer and in-app browser close on system Back (browser → table →
  lightbox overlay order).

## Not ported from ios-native yet

This is a first-pass core client; these iOS features/optimizations are
intentionally skipped and can be added later:

- Agents / herdr coding-agent screens, prompts, file browser, workspace
  artifacts, remote terminal, and desktop/screen streaming (WebRTC / remote
  desktop).
- Speech features beyond voice messages: keyboard dictation / speech
  recognition, voice-note transcription, and read-aloud / TTS of assistant
  replies.
- Image annotation/editing before sending, Markdown Mermaid blocks, link
  preview cards, and video/file download UI beyond the open-in-system-viewer
  card.
- Remote push notifications when the app process is killed (the Mac/relay
  push path and APNs-equivalent service), widgets, Live Activities-style
  ongoing notifications, share sheet/import/export, live translation,
  bots/rooms/personal agents, GTD/projects parity beyond the workspace picker,
  audio/haptics polish.
- Transport extras: E2E gzip frames, iOS link probes/tailnet/RTC upgrades,
  automatic LAN-vs-relay route selection (direct `http://` pairing links do
  work), background socket pause/resume timers, and cross-restart persistence
  of message lists and outbox attachments (remote image bytes do have a disk
  cache).
- Full parity of iOS Markdown link cards and some advanced Markdown extras;
  chat auto-follows streaming output while the user stays near the bottom and
  pauses when scrolled away.
- Verification gaps: E2E relay end-to-end against a live relay, real-camera
  QR scanning and camera capture, gallery/clipboard image success paths,
  physical-device signing/install, `403 device_revoked` handling, Asset Store
  fallback, large-attachment/upload paths, and real-device microphone capture
  with audible voice playback (and the microphone permission denial, voice
  `404` fallback and 120 s auto-stop paths) were not exercised on the
  emulator.
