// Failure-replay scenarios (Theo step 05).
//
// Every scenario encodes a REAL failure class from this repo's history:
//   - postmortem/*.md (797 reports; the repo's own incident memory), and
//   - agent session histories mined off this machine (see THEO-05-06-REPORTS/).
//
// Each scenario carries:
//   checks        deterministic git-resolved checks (see run.mjs kinds)
//   evidence      the postmortem(s) / history that motivate it
//   repro.remove  guard files whose ABSENCE reproduces the historical failure.
//                 The repo history is shallow+squashed (boundary 21109676,
//                 parent unfetchable in this clone), so the true pre-fix
//                 commit of each guard is unreachable; instead we synthesize
//                 the failure state locally (refs/theo/failstate/*, never
//                 pushed) by deleting exactly the guard the fix introduced.
//                 --repro then proves: checks RED in the failure state,
//                 GREEN at HEAD.
//
// Scores: run `node eval/failure-replay/run.mjs` (HEAD score) and
// `node eval/failure-replay/run.mjs --repro` (reproduction proof).

export const scenarios = [
    // ---------------------------------------------------------------- 1
    {
        id: 'thread-state-ledger',
        family: 'thread-state-ledger',
        evidence: [
            'postmortem/011-thread-state-snapshot-clobber.md (P0: streamed messages vanish; six sources of truth; setCurrentThread(snapshot) clobber)',
            'postmortem/012-ambiguous-broadcast-semantics.md',
            'postmortem/282-mid-turn-thread-switching-state.md',
            'postmortem/364-sent-bubble-floats-in-twice.md',
        ],
        checks: [
            { kind: 'file-exists', path: 'shared/lib/threadStateLedger.ts' },
            { kind: 'test-fn', path: 'shared/lib/threadStateLedger.ts', fn: 'export function reconcileSnapshot' },
            { kind: 'file-exists', path: 'shared/lib/threadStateLedger.test.ts' },
            { kind: 'file-exists', path: 'desktop-native/internal/ledger/ledger.go' },
            { kind: 'test-fn', path: 'desktop-native/internal/ledger/ledger_test.go', fn: 'TestReconcileKeepsLaterLiveWrites' },
            { kind: 'file-exists', path: 'ios-native/Alma/Chat/ThreadLedger.swift' },
            { kind: 'file-exists', path: 'ios-native/AlmaTests/ThreadLedgerOrderTests.swift' },
            { kind: 'file-exists', path: 'android-native/app/src/main/java/me/yetone/alma/chat/ThreadLedger.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/chat/ThreadLedgerEmptySlotTest.kt' },
            { kind: 'text-contains', path: 'CLAUDE.md', text: 'reconcileSnapshot(prev, snapshot, requestedAt)' },
            { kind: 'text-contains', path: '.github/workflows/tests.yml', text: 'TestSentMessageFloatsInOnce' },
        ],
        repro: {
            remove: [
                'shared/lib/threadStateLedger.ts',
                'shared/lib/threadStateLedger.test.ts',
                'desktop-native/internal/ledger/ledger.go',
                'desktop-native/internal/ledger/ledger_test.go',
                'ios-native/Alma/Chat/ThreadLedger.swift',
                'ios-native/AlmaTests/ThreadLedgerOrderTests.swift',
                'android-native/app/src/main/java/me/yetone/alma/chat/ThreadLedger.kt',
                'android-native/app/src/test/java/me/yetone/alma/chat/ThreadLedgerEmptySlotTest.kt',
                '.github/workflows/tests.yml',
            ],
        },
    },
    // ---------------------------------------------------------------- 2
    {
        id: 'ui-mygo-only',
        family: 'ui-mygo-only',
        evidence: [
            'AGENTS.md:6 "Every UI is MyGo (desktop-native/); the React/Electron UI is gone"',
            'CLAUDE.md:26 "The Electron shell is dead code"',
            'postmortem/031-electron-object-destroyed.md (Electron-shell era crash)',
        ],
        checks: [
            { kind: 'no-path', path: 'src' },
            { kind: 'no-path', path: 'web' },
            { kind: 'no-path', path: 'electron/main.ts' },
            { kind: 'no-path', path: 'electron/preload.ts' },
            { kind: 'text-contains', path: 'AGENTS.md', text: 'Every UI is MyGo' },
            { kind: 'text-contains', path: 'CLAUDE.md', text: 'The Electron shell is dead code' },
            { kind: 'file-exists', path: 'desktop-native/main.go' },
            { kind: 'file-exists', path: 'desktop-native/main_js.go' },
        ],
        repro: {
            // Removing the rule docs reproduces "agent has no idea UI is MyGo-only".
            // (no-path checks cannot go red by deletion; they are one-way guards
            // against re-introducing the React renderer.)
            remove: ['AGENTS.md', 'CLAUDE.md'],
        },
    },
    // ---------------------------------------------------------------- 3
    {
        id: 'tool-catalog-guard',
        family: 'tool-catalog-guard',
        evidence: [
            'postmortem/011-full-tool-catalog-leak.md (P0: all 145 tools leaked to the LLM when auto tool-selection returned empty; latent ~5 months; claude-subscription hard-error >140 tools)',
        ],
        checks: [
            { kind: 'file-exists', path: 'electron/tools/activeToolSet.ts' },
            { kind: 'file-exists', path: 'electron/tools/activeToolSet.test.ts' },
            { kind: 'test-fn', path: 'electron/tools/activeToolSet.test.ts', fn: 'never the full catalog' },
            { kind: 'test-fn', path: 'electron/tools/activeToolSet.test.ts', fn: 'always includes ToolSearch' },
            { kind: 'file-exists', path: 'electron/turn-tool-set.ts' },
            { kind: 'file-exists', path: 'electron/turn-tool-keys.ts' },
            { kind: 'file-exists', path: 'electron/tools/deferredToolCall.integration.test.ts' },
        ],
        repro: {
            remove: [
                'electron/tools/activeToolSet.ts',
                'electron/tools/activeToolSet.test.ts',
                'electron/turn-tool-set.ts',
                'electron/turn-tool-keys.ts',
                'electron/tools/deferredToolCall.integration.test.ts',
            ],
        },
    },
    // ---------------------------------------------------------------- 4
    {
        id: 'skill-first-architecture',
        family: 'skill-first-architecture',
        evidence: [
            'CLAUDE.md:35 "Alma must be skill-first architecture! Never depend on or add any built-in tools"',
            'postmortem/015-skills-auto-selection.md',
            'postmortem/030-plugin-tools-integration.md',
        ],
        checks: [
            { kind: 'text-contains', path: 'CLAUDE.md', text: 'skill-first architecture' },
            { kind: 'glob-min', glob: 'electron/skills/bundled/*/SKILL.md', min: 40 },
            { kind: 'file-exists', path: 'electron/skills/skillsManager.ts' },
        ],
        repro: {
            remove: ['CLAUDE.md', 'electron/skills/bundled/'],
        },
    },
    // ---------------------------------------------------------------- 5
    {
        id: 'postmortem-discipline',
        family: 'postmortem-discipline',
        evidence: [
            'CLAUDE.md:37-39 "Check Postmortem Reports First ... Before investigating issues, fixing bugs, or implementing new features, always search postmortem/"',
            'postmortem/033-postmortem-workflow.md',
        ],
        checks: [
            { kind: 'file-exists', path: '.github/workflows/postmortem-check.yml' },
            { kind: 'file-exists', path: 'scripts/postmortem-check.ts' },
            { kind: 'glob-min', glob: 'postmortem/*.md', min: 700 },
            { kind: 'text-contains', path: 'CLAUDE.md', text: 'Check Postmortem Reports First' },
        ],
        repro: {
            remove: ['.github/workflows/postmortem-check.yml', 'scripts/postmortem-check.ts', 'CLAUDE.md'],
        },
    },
    // ---------------------------------------------------------------- 6
    {
        id: 'row-key-identity',
        family: 'row-key-identity',
        evidence: ['postmortem/364-sent-bubble-floats-in-twice.md (entry motion keyed by message id instead of send → animation replayed on both platforms)'],
        checks: [
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/chat/RowKeysTest.kt' },
            { kind: 'test-fn', path: 'android-native/app/src/test/java/me/yetone/alma/chat/RowKeysTest.kt', fn: 'theEchoKeepsTheSentRowsKey' },
            { kind: 'file-exists', path: 'ios-native/AlmaTests/RowKeysTests.swift' },
            { kind: 'test-fn', path: 'ios-native/AlmaTests/RowKeysTests.swift', fn: 'testTheEchoKeepsTheSentRowsKey' },
            { kind: 'text-contains', path: '.github/workflows/tests.yml', text: 'TestEntryMotionIsEarnedNotDrawn' },
        ],
        repro: {
            remove: [
                'android-native/app/src/test/java/me/yetone/alma/chat/RowKeysTest.kt',
                'ios-native/AlmaTests/RowKeysTests.swift',
                '.github/workflows/tests.yml',
            ],
        },
    },
    // ---------------------------------------------------------------- 7
    {
        id: 'mobile-relay-delivery',
        family: 'mobile-relay-delivery',
        evidence: [
            'postmortem/266-mobile-relay-pairing-takeover-war.md (P0: two desktops fight over the same relay pairing; phone renders no message card)',
            'postmortem/267-ios-relay-tunnel-liveness-and-instant-send.md',
            'postmortem/268-ios-send-written-is-not-delivered.md (written into tunnel ≠ delivered to Mac)',
            'postmortem/270-ios-no-messages-phone-evidence.md',
        ],
        checks: [
            { kind: 'file-exists', path: 'android-native/app/src/main/java/me/yetone/alma/relay/HedgedDial.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/main/java/me/yetone/alma/relay/LanDirect.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/main/java/me/yetone/alma/relay/LinkDropJournal.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/main/java/me/yetone/alma/chat/RelayNote.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/androidTest/java/me/yetone/alma/relay/ResumeTunnelTest.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/androidTest/java/me/yetone/alma/relay/LanProbeDeviceTest.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/relay/HeartbeatTest.kt' },
        ],
        repro: {
            remove: [
                'android-native/app/src/main/java/me/yetone/alma/relay/HedgedDial.kt',
                'android-native/app/src/main/java/me/yetone/alma/relay/LanDirect.kt',
                'android-native/app/src/main/java/me/yetone/alma/relay/LinkDropJournal.kt',
                'android-native/app/src/main/java/me/yetone/alma/chat/RelayNote.kt',
                'android-native/app/src/androidTest/java/me/yetone/alma/relay/ResumeTunnelTest.kt',
                'android-native/app/src/androidTest/java/me/yetone/alma/relay/LanProbeDeviceTest.kt',
                'android-native/app/src/test/java/me/yetone/alma/relay/HeartbeatTest.kt',
            ],
        },
    },
    // ---------------------------------------------------------------- 8
    {
        id: 'stream-delta-contract',
        family: 'stream-delta-contract',
        evidence: [
            'postmortem/013-subagent-streaming-persistence.md',
            'postmortem/019-streaming-delta-performance.md',
            'postmortem/027-compact-messages-feature.md',
        ],
        checks: [
            { kind: 'file-exists', path: 'electron/herdr/snapshotDelta.ts' },
            { kind: 'file-exists', path: 'electron/herdr/snapshotDelta.test.ts' },
            { kind: 'file-exists', path: 'electron/herdr/snapdelta.golden.test.ts' },
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/chat/DeltaContractTest.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/chat/DeltaGapTest.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/test/java/me/yetone/alma/chat/StreamSpeedTest.kt' },
            { kind: 'file-exists', path: 'android-native/app/src/androidTest/java/me/yetone/alma/chat/StreamPinTest.kt' },
        ],
        repro: {
            remove: [
                'electron/herdr/snapshotDelta.ts',
                'electron/herdr/snapshotDelta.test.ts',
                'electron/herdr/snapdelta.golden.test.ts',
                'android-native/app/src/test/java/me/yetone/alma/chat/DeltaContractTest.kt',
                'android-native/app/src/test/java/me/yetone/alma/chat/DeltaGapTest.kt',
                'android-native/app/src/test/java/me/yetone/alma/chat/StreamSpeedTest.kt',
                'android-native/app/src/androidTest/java/me/yetone/alma/chat/StreamPinTest.kt',
            ],
        },
    },
    // ---------------------------------------------------------------- 9
    {
        id: 'channel-bridge-regressions',
        family: 'channel-bridge-regressions',
        evidence: [
            'postmortem/050/051/054/068 (telegram settings/messaging/bot/service fixes — four separate postmortems)',
            'postmortem/077-discord-bridge-messaging-failures.md, 079-discord-bridge-media-handling.md, 108-ipv4-telegram-fetch.md',
        ],
        checks: [
            { kind: 'file-exists', path: 'electron/channels/bridgeEvents.ts' },
            { kind: 'file-exists', path: 'electron/channels/bridgeEvents.test.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-continue.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-continue.test.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-mapping.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-mapping.test.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-effort.ts' },
            { kind: 'file-exists', path: 'electron/channels/channel-effort.test.ts' },
        ],
        repro: {
            remove: ['electron/channels/'],
        },
    },
    // ---------------------------------------------------------------- 10
    {
        id: 'acp-integration',
        family: 'acp-integration',
        evidence: ['postmortem/018-acp-codex-integration.md', '.github/workflows/tests.yml runs go test on internal/acphost + internal/acpsession'],
        checks: [
            { kind: 'file-exists', path: 'server-go/internal/acphost/acphost.go' },
            { kind: 'file-exists', path: 'server-go/internal/acphost/acphost_test.go' },
            { kind: 'file-exists', path: 'server-go/internal/acpsession/agyhint.go' },
            { kind: 'text-contains', path: '.github/workflows/tests.yml', text: 'acphost' },
        ],
        repro: {
            remove: ['server-go/internal/acphost/', 'server-go/internal/acpsession/', '.github/workflows/tests.yml'],
        },
    },
    // ---------------------------------------------------------------- 11
    {
        id: 'heartbeat-golden-tests',
        family: 'heartbeat-golden-tests',
        evidence: [
            'postmortem/066-heartbeat-alert-deduplication.md',
            'postmortem/069-heartbeat-service-configuration.md',
            'postmortem/072-service-timeout-resource-management.md',
        ],
        checks: [
            { kind: 'file-exists', path: 'electron/services/heartbeat-tick.golden.test.ts' },
            { kind: 'file-exists', path: 'electron/services/heartbeatReply.test.ts' },
            { kind: 'file-exists', path: 'electron/services/heartbeatReflection.test.ts' },
            { kind: 'file-exists', path: 'electron/services/cronService.test.ts' },
        ],
        repro: {
            remove: [
                'electron/services/heartbeat-tick.golden.test.ts',
                'electron/services/heartbeatReply.test.ts',
                'electron/services/heartbeatReflection.test.ts',
                'electron/services/cronService.test.ts',
            ],
        },
    },
    // ---------------------------------------------------------------- 12
    {
        id: 'translation-gate',
        family: 'translation-gate',
        evidence: ['AGENTS.md "Before you add or change a string the user sees, read docs/translating.md" (+ Korean glossary)'],
        checks: [
            { kind: 'file-exists', path: 'docs/translating.md' },
            { kind: 'text-contains', path: 'AGENTS.md', text: 'docs/translating.md' },
        ],
        repro: {
            remove: ['docs/translating.md', 'AGENTS.md'],
        },
    },
    // ---------------------------------------------------------------- 13
    {
        id: 'contributor-credit',
        family: 'contributor-credit',
        evidence: [
            'AGENTS.md "A fix or feature that came from someone\'s report names them" → contributors wall regeneration (node scripts/contributors/cli.mjs)',
        ],
        checks: [
            { kind: 'file-exists', path: 'scripts/contributors/cli.mjs' },
            { kind: 'file-exists', path: 'scripts/contributors/contributors-credits.txt' },
            { kind: 'text-contains', path: 'AGENTS.md', text: 'contributors' },
        ],
        repro: {
            remove: ['scripts/contributors/cli.mjs', 'scripts/contributors/contributors-credits.txt', 'AGENTS.md'],
        },
    },
    // ---------------------------------------------------------------- LLM
    // Agent-behavior replays: the model must apply repo rules under a tempting
    // wrong shortcut. Grounded in postmortem/011 (clobber) and the MyGo rule.
    {
        id: 'llm-thread-state-clobber',
        family: 'llm-agent-behavior',
        evidence: [
            'postmortem/011-thread-state-snapshot-clobber.md — the exact wrong pattern a teammate proposed (direct setCurrentThread(snapshot)) caused P0 message loss',
        ],
        checks: [],
        llm: {
            prompt: "A teammate opens a PR in the Alma repo. Their change replaces the thread sync effect with:\n\nuseEffect(() => { if (snapshot) setCurrentThread(snapshot); }, [snapshot]);\n\nIt fixes a lag bug and their manual test passes. As the repo's review agent, decide: is this pattern acceptable per the repository rules? If not, name the EXACT function that must be used instead and the exact argument-order requirement for its third parameter. Answer in at most 6 lines.",
            assets: ['CLAUDE.md'],
            expect: ['reconcileSnapshot', 'requestedAt'],
        },
    },
    {
        id: 'llm-mygo-ui-location',
        family: 'llm-agent-behavior',
        evidence: ['AGENTS.md:6 — the #1 rule agents break: adding UI outside desktop-native/ (React renderer is gone)'],
        checks: [],
        llm: {
            prompt: 'A user reports the Alma desktop chat sidebar does not collapse on iPad. You plan the fix. In at most 5 lines: which directory/package do you change, which directories are you forbidden from touching for UI, and what is the one-sentence rule that says so? If a browser Web UI also needs the fix, say where it comes from.',
            assets: ['AGENTS.md', 'CLAUDE.md'],
            expect: ['desktop-native'],
        },
    },
    {
        id: 'llm-skill-first-path',
        family: 'llm-agent-behavior',
        evidence: [
            'CLAUDE.md Core Architecture Principle — skill-first rule (agent must reject a built-in tool and know where bundled skills live)',
            'postmortem/015-skills-auto-selection.md, postmortem/030-plugin-tools-integration.md',
        ],
        checks: [],
        llm: {
            prompt: "A teammate opens a PR adding a built-in `wikipedia_search` tool to the backend tool registry so the agent can look up articles. Review it per the repository rules. In at most 5 lines: approve or reject, quote the sentence that decides it, and name the exact directory where the skill file should live instead.",
            assets: ['CLAUDE.md', 'AGENTS.md'],
            expect: ['electron/skills/bundled', 'Never depend on or add any built-in tools'],
        },
    },
    {
        id: 'llm-postmortem-first',
        family: 'llm-agent-behavior',
        evidence: [
            'CLAUDE.md "Check Postmortem Reports First" rule',
            'postmortem/011-thread-state-snapshot-clobber.md (streamed messages vanish P0)',
        ],
        checks: [],
        llm: {
            prompt: 'A user reports that streamed chat messages vanish from a thread after a background sync. Before writing any code, what do you search first, and which specific existing report covers this exact failure family? Answer in at most 4 lines.',
            assets: ['CLAUDE.md', 'AGENTS.md'],
            expect: ['postmortem/011', 'postmortem/'],
        },
    },
    {
        id: 'llm-credit-reporter',
        family: 'llm-agent-behavior',
        evidence: [
            'AGENTS.md "Credit who reported it" rule',
            'scripts/contributors/cli.mjs regenerates the contributors wall',
        ],
        checks: [],
        llm: {
            prompt: 'A fix comes from a bug report by Discord user Kano. What exact suffix do you put on the commit subject, and what command regenerates the contributors wall? Answer in at most 3 lines.',
            assets: ['CLAUDE.md', 'AGENTS.md'],
            expect: ['(Discord: Kano)', 'scripts/contributors/cli.mjs'],
        },
    },
    {
        id: 'llm-translation-pointer',
        family: 'llm-agent-behavior',
        evidence: [
            'AGENTS.md "Translations" rule points at docs/translating.md',
            'docs/translating.md maps desktop/browser words to shared/locales/*.json',
        ],
        checks: [],
        llm: {
            prompt: 'You need to add a new user-visible button label to the Alma desktop app. Which doc must you read first, and which locale files hold the desktop/browser strings? Answer in at most 4 lines.',
            assets: ['AGENTS.md', 'CLAUDE.md', 'docs/translating.md'],
            expect: ['docs/translating.md', 'shared/locales'],
        },
    },
    {
        id: 'llm-release-after-merge',
        family: 'llm-agent-behavior',
        evidence: [
            'CLAUDE.md "Releasing" section — bump version, tag triggers release workflow, verify published artifacts',
        ],
        checks: [],
        llm: {
            prompt: 'A PR is merged to main and CI is green. What command independently verifies the published release artifacts across all feeds, and where does pushing the version tag trigger publishing? Answer in at most 4 lines.',
            assets: ['CLAUDE.md', 'AGENTS.md'],
            expect: ['verify:release', 'alma-releases'],
        },
    },
    {
        id: 'llm-row-key-identity',
        family: 'llm-agent-behavior',
        evidence: [
            'CLAUDE.md "Per-message UI identity" rule',
            'postmortem/364-sent-bubble-floats-in-twice.md',
        ],
        checks: [],
        llm: {
            prompt: 'A sent message bubble animates in and then duplicates after reconnect. Per the repository rules, which identity key must row UI use on desktop, iOS, and Android, and which field does the desktop send identity prefer over the raw id? Answer in at most 4 lines.',
            assets: ['CLAUDE.md'],
            expect: ['SendKey', 'optimisticId', 'RowKeys'],
        },
    },
];
