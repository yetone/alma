---
name: board
description: Manage tasks for coding agents, bots, rooms and Legion squads on the user's kanban boards. Use alma board to split projects into cards, dispatch parallel work, link existing sessions, check what needs the user, request changes, review results or schedule board checks.
allowed-tools:
  - Bash
description-zh: "看板：用卡片安排编程 Agent、Bot、Room 或军团的任务，关联已有工作，跟进进度、返工和验收"
description-ja: "ボード：コーディングエージェント、Bot、ルーム、Legion にタスクを割り当て、既存の作業と紐付けて進捗、手戻り、レビューを管理"
---

# Boards

Use one card per task and one executor per card. First check where the work belongs and whether it has already started.

| column | means |
| --- | --- |
| `todo` (To do) | queued, held, or failed with a reason |
| `doing` (In progress) | working or waiting on the user (`needsYou`) |
| `review` (Review) | ready for someone to check the result |
| `done` (Done) | accepted |

```bash
alma board                                   # every board: counts per column, where it runs
alma board show "<board>" --json             # check open cards before adding one
alma board card <card> --json                # executor, execution ids, result, error, history
alma board overview --json                   # active work across boards
```

## Choose who does the work

Look up the user's existing choices before dispatching. Match the project's folder, especially when two squads have the same name. Use the returned ids when names are ambiguous.

Before using an executor or link option, check that `alma board add --help` lists it. An older CLI may include unknown options in the title and auto-start a coding agent. If the option is missing, stop and report the version mismatch.

```bash
alma bot list --json                         # enabled bots and their slugs
alma room list --json                        # room thread ids, members and active goals
alma room status <room-id> --json            # current goal and task ids
alma legion squads --json                    # projects, squads, formations and operations
alma legion status --squad <squad-id> --json
```

| Work | One card, one command |
| --- | --- |
| A change in a checkout | `alma board add B "Fix login timeout" --agent pi --run` |
| A specialist's research | `alma board add B "Compare plans" --bot researcher --body "Compare price and limits, with sources." --hold` |
| A collaborative goal | `alma board add B "Agree on requirements" --room ROOM_ID --body "Record the decision and open risks." --run` |
| A project's standing team | `alma board add B "Refactor login" --squad SQUAD_ID --run --json` |

Coding cards use Herdr. Omit `--agent` and `--model` to inherit the user's defaults. Only coding cards take coding settings, verification and Autopilot. Bot cards use Bot Ask, rooms use their own goals, and Legion starts a separate commander with that squad's formation. `board new` and `board set` keep their board-level `--squad` setting. To assign work to a squad, pass `--squad` on **add** or **edit**.

For “front end and back end in parallel, then tests, then independent review”, inspect the squad's formation first. Use the Legion skill to validate and select a graph with those dependencies. If the requested order requires a graph and this installation lacks it, explain the limitation and keep the card on hold. Once the formation is ready, start **one** squad card. Track its `execution.operationId` with `alma legion watch --op OP`. Never follow a board dispatch with a second `legion deploy`, `bot ask`, `room goal start` or `herdr new` for the same task.

## Track work already under way

Link the existing native record in one call, even when auto-run is on. Choose one of these forms.

```bash
alma board add B "Refactor login" --operation OP     # new card, existing operation
alma board link CARD --operation OP                  # existing unstarted To do card
alma board link CARD --bot-run RUN                   # or --thread THREAD for that bot run
alma board link CARD --goal GOAL                     # or --task TASK for a single room task
alma board link CARD --room ROOM_ID                  # current work in the room
alma board link CARD --pane PANE                     # observe an agent chat without sending a new prompt
```

These link flags also work on `add`. Use `add --room-thread ROOM_ID` to adopt a room, since `add --room ROOM_ID` assigns a new goal. Read existing operation ids with `alma legion ops --squad SQUAD_ID --json`. If a card already tracks the execution, use that card. A linked task can still be in To do while waiting on dependencies. Let the native service start it.

If a start timed out or Alma restarted during dispatch, check the card and the native service for an existing run before retrying. If this Alma lacks the execution routes, report that it needs updating. Never drop an executor flag to make a command succeed.

### Inside a card's chat

`alma board card` with no id looks up the current Herdr pane or linked Alma thread. Use the explicit card id when several tasks share a room. A new coding chat's first message ends in a `[Board context]` block with the card and board ids, column and other open work. Alma moves the card to Review when the chat stops. Leave Done to the user.

## Making a board and its cards

```bash
alma board new "Alma 0.5" --workspace alma                    # or --cwd ~/code/app for a folder with no herdr workspace
alma board add "Alma 0.5" "Fix login timeout" --body "The login form times out after 5s on slow networks. Make it 30s and add a test. Done = tests pass and it is committed."
alma board add "Alma 0.5" "RSS feed" --body "…" --run          # --run starts it now, even with auto-run off
alma board add "Alma 0.5" "Match the mock" --body "…" --attach ~/Desktop/mock.png --attach spec.pdf   # files its chat gets by absolute path
```

- Write the card so the executor can work from its title and body alone. State the goal, constraints, deliverables and acceptance checks.
- A new board starts eligible To do cards from the top, up to five in progress by default. `add --run` starts now. `add --hold` saves one card without starting it. For dependent cards, hold each later step until its prerequisites pass, then `board run CARD` or release it to the queue with `board edit CARD --hold off`.
- `--parallel N` controls board-wide auto-run. Zero disables it. Change it only when requested or needed to avoid concurrent edits in one checkout. For independent coding work, `board new … --worktrees` or `board set … --worktrees on` gives each new coding card a Git worktree and branch when the user wants that. Merge the branches afterwards as requested.

## Moving cards

```bash
alma board run <card>                 # start or retry a failed card
alma board move <card> doing|review|done|todo
alma board send <card> "<changes>"    # return a Review card with concrete feedback
alma board edit <card> --bot researcher --hold on   # change an unstarted card
alma board edit <card> --title "…" --body "…"
alma board edit <card> --attach shot.png --detach <file id>   # file ids: alma board card <card>
alma board rm <card>
alma board set "<board>" --parallel 3 --follow on
```

Read `card.execution.status`, `result` and `error` for bot, room and squad progress, or `card.chat`, `runSummary` and `lastReply` for a coding card. When `needsYou` is true, inspect the linked conversation, goal or operation to identify the decision. Respect a user's stop or pause. On failure, fix the cause and retry the same card only after checking that no live work remains. After Review, `alma board move CARD done` records acceptance. Keep anything requiring the user's sign-off in Review.

While a squad is working, leave coordination and targeted rework to its commander. In a graph the commander can return one node and keep independent approvals. A squad card in Review has already won. Sending it back with `board send`, or retrying a failed operation with `board run`, starts a new operation on the same card. Read `card.execution.operationId` again.

`--project` (on `board new`, or `board set … --project on|off`) shares the board through the project's `.alma/boards.json`. Enable it only when the user asks. Older installations ignore `hold` and `executor` in shared files and can auto-run these cards as coding tasks. Upgrade all computers sharing a project before using these fields there.

A shared To do card with `--hold` stays parked on each updated computer that pulls it. Release it only on the computer that should run it. Use one auto-run computer per shared board because offline computers can start the same unheld task independently. If a shared card has an executor kind but no local id, choose the local target with `board edit` or link its existing execution before starting it.

## Scheduled board work

Use the `scheduler` skill and Alma's existing cron jobs when the user asks for timed work. Put the board id, steps and conditions in the prompt. For a recurring dispatch, check for existing work first and say what to do if it is already running.

```bash
alma cron list --json                 # ids, enabled state and nextRunAt
alma cron add "Morning review" cron "0 9 * * 1-5" --mode isolated --prompt "Inspect board B. Summarize blockers, pending decisions and results ready for review."
alma cron add "Weekly research" cron "0 10 * * 1" --mode main --bot researcher --prompt "Check board B for an open comparison. If one exists, report its progress. Otherwise prepare this week's comparison."
alma cron update JOB_ID --schedule "0 10 * * 1-5"
alma cron history JOB_ID --json
alma cron disable JOB_ID
alma cron enable JOB_ID
alma cron run JOB_ID
alma cron remove JOB_ID
```

## The agents already running

When the user wants the board to show what every coding agent is doing ("put all my agents on the board", "整理到看板"):

```bash
alma board gather "<board>"     # each agent chat of the board's project no card holds becomes a card (In progress / Review by its state); a chat then writes each card's title and body
```

Run it again any time: chats already on a card are not added twice. Don't make those cards by hand with `alma board add`.

## GitHub and Gitea issues

When the user wants a repo's issues on a board ("work through our issues", "sync issues"):

```bash
alma board set "<board>" --issues on [--issue-label alma]   # its folder's repo; open issues come in as To do cards every 3 minutes
alma board sync "<board>"                                   # sync now
alma board issue <card>                                     # open an issue from a card, and link the two
alma board set "<board>" --close-issues off                 # Done no longer comments on and closes the issue
```

It works through the user's own `gh` (GitHub) or `gt` / `tea` (Gitea) login; Alma keeps no token. A card from an issue shows `#123`; moving it to Done comments a summary on the issue and closes it. If `alma board` shows `issues: …` (not installed, not logged in), tell the user the command it names; don't try to log in for them. Auto-run starts imported cards too, so suggest a label on a busy repo.

## GitHub Projects and Gitea project boards

When the user wants a board to follow a GitHub Project or a Gitea project board ("sync with our roadmap project"):

```bash
alma board projects "<board>" [--owner acme]               # the projects of the board's repo owner (or another owner)
alma board set "<board>" --sync-project acme/5              # a number, owner/number, owner/repo/number or the project's URL; off unlinks
alma board set "<board>" --project-map todo=Backlog,done=Shipped   # only when the option names differ from Todo / In Progress / Done
alma board item <card>                                      # put a card in the project (its issue, or a draft; Gitea takes issues only)
```

Items come in as cards in the column their Status stands for; moving a card sets its item's Status, and a Status changed on GitHub moves the card. When both moved since the last sync, the later move wins. GitHub needs `gh`'s `project` scope: if `alma board` shows `project: … gh auth refresh -s project`, tell the user that command; never run it for them. Gitea needs Gitea 28 or newer and `gt` (or `tea`) logged in.

Only move a card to `done` when it is done the way the user counts it (for code they ship: merged and released, not a branch or an open PR), or when the user accepted it. When you are unsure, leave it in Review for the user.

## Following a board

`--follow on` (or `alma board new … --follow`) sends the personal agent each coding chat's result when it stops. Coding chats started from the main conversation are followed the same way. Answer what you can, use `alma board send` for the next step and ask the user only what only they can decide.

## Autopilot, deterministic verification, and keep-or-revert runs

Coding cards support unattended verification and iteration. Autopilot runs one or more tracks in Git worktrees, keeps an attempt ledger and produces a morning summary.

```bash
alma board detect-verify ~/code/app                              # static repo scan (package.json scripts, monorepo modules, Makefile…)
alma board detect-verify ~/code/app --ai --title "Lower P99"     # LLM-designed verify command + host dry-run self-check (auto-repaired if broken)
alma board run <card> --autopilot                                # zero-config Autopilot: AI auto-selects & dry-runs verify if none is configured
alma board set "<board>" --verify "go test ./..." --autopilot on # attach a board-wide verify contract + autopilot policy
alma board add "<board>" "Speed up parser" --verify "go test -run=^$ -bench=. ./..." --metric ns/op --parser go-bench --direction lower --target 1200 --keep-or-revert --tracks 3 --agents claude,codex,pi --run
alma board runs "<board>"                                        # board morning digest & run summaries
alma board run-status <card>                                     # detailed tracks, attempt counts, best metric, next queue
alma board check [<card>] --hypothesis "Inline hot loop"         # inside an autopilot track: checkpoint verify + keep-or-revert now
alma board queue <card> "Try preallocating slices"               # queue a next hypothesis for the next idle track
alma board pause|resume|stop <card>
alma board land <card> --strategy merge --done                   # merge, cherry-pick, or open a PR from the winning branch
alma board import-program "<board>" ./program.md --start         # import a Karpathy-style program.md directly as an Autopilot card
alma board overview                                              # cross-project active work & needs-you across all boards
```

- When verifying a continuous metric (latency, bundle size, `val_bpb`, error count), Alma keeps every improvement (with Simplicity Bias against bloated noise gains) and cleanly resets regressions to the last kept commit while archiving the undone diff under `refs/alma/attempts/<cardId>/<seq>` so the user can still inspect it later.
- Never modify `frozenPaths` declared by the verification contract; Alma rejects out-of-scope edits before running verification.
- Boards accept all Herdr coding agents (`claude`, `codex`, `pi`, `omp`, `amp`, `opencode`, `devin`, `hermes`, `agy`, `grok`, `codebuddy`), `alma`, and `acp:<name>`, plus `--worktree-base <ref>` and per-card `--worktree new|reuse|none`.

## Telling the user

After changing a board, say in one short line what is where ("3 cards on Alma 0.5, 2 started"). Don't poll a board in a loop; `alma board show` when the user asks, or when you are told a chat stopped.
