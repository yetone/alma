# Legion — standing squads of agents

A **legion** is the person's standing roster of agents. Each **unit** has a
callsign (Alpha, Bravo …), a role, an agent (Alma, Claude Code, Codex, pi,
agy), an optional model and computer, and a record: operations fought, won,
and sent back. A **squad** is a set of units bound to one project, with:

- a **formation**: how its members work together;
- standing **orders**: budget, time limit, worktrees, never push to `main`;
- **objectives**: the test commands that decide whether an operation is won.

An **operation** is a squad sent on a task. Its commander is a Lead
conversation (docs/lead.md). In the four built-in formations the commander
uses `alma legion spawn`. The Graph formation dispatches eligible members
through the same Lead service when their inputs have been accepted.

Code:

- `server-go/internal/legion/` holds the rules, storage, operations, graph
  scheduler and routes. The legacy Node service in `electron/legion/`
  supports the original four formations. Graph requires the Go service.
- `electron/skills/bundled/legion/SKILL.md`: the managed `legion` skill.
- `bin/alma legion`: the CLI.
- `desktop-native/internal/app/lg_page.go`: the desktop page on
  `/agents/legion`.

The data lives in `<userData>/legion/legion.json`, a single JSON file.

## Roles

| id | en | zh |
| --- | --- | --- |
| `cmd` | Commander | 指挥官 |
| `eng` | Engineer | 工兵 |
| `rev` | Reviewer | 审查官 |
| `sco` | Scout | 斥候 |

## Ranks

Level *i* needs `RANK_WINS[i]` won operations: 0, 1, 3, 6, 10, 15, 22 or 30.
The levels run Recruit, Corporal, Sergeant, Second Lieutenant, Lieutenant,
Captain, Major and Colonel. From Lieutenant up, a unit also needs a win rate
of at least 80%. When a squad is staffed, veterans of the role come first,
best rank first; recruits fill the rest.

## Formations

| id | play |
| --- | --- |
| `relay` | One engineer at a time; each starts when the previous one has finished and been checked. |
| `pincer` | The task is split by area and every engineer starts at once; the reviewer checks the whole at the end. |
| `race` | Every engineer gets the same task in its own worktree; the reviewer keeps the best attempt. |
| `cover` | The engineer does one step, then the reviewer checks it, then the next step. |
| `graph` | Each node receives the accepted results of all its direct predecessors. Independent work can proceed in parallel. |

### Setting up a graph

In the squad's formation section choose **Graph**. Assign an existing
member to each role in the editor, connect the outputs to the inputs and
rehearse the order before saving. The rehearsal calculates dependencies
locally and creates no operation, chats or worktrees. The positions are
for display only. The server rechecks the graph on save and deployment.

For the CLI, start with `alma legion squads --json`. When two projects have
squads with the same name, use the squad ID with `--squad`. Use member IDs
or callsigns from the selected squad. Here Luna and Orion work on the web
and API changes independently. Sierra tests the pair and Echo reviews
the test evidence. Save this as `login.json` after adjusting the assignments.
The shell examples use a squad named `web` and `jq` to read the operation ID.

```json
{
  "nodes": [
    {"id":"web","unitId":"luna","title":"Web","task":"Update the login form","deliverable":"Diff and component tests"},
    {"id":"api","unitId":"orion","title":"API","task":"Update session handling","deliverable":"API changes and checks"},
    {"id":"test","unitId":"sierra","title":"Integration","task":"Verify both changes together","deliverable":"Test report"},
    {"id":"audit","unitId":"echo","title":"Review","task":"Check the changes independently","deliverable":"Review findings"}
  ],
  "edges": [
    {"from":"web","to":"test"},
    {"from":"api","to":"test"},
    {"from":"test","to":"audit"}
  ]
}
```

```sh
alma legion graph validate --squad web --file login.json
alma legion graph set --squad web --file login.json
alma legion graph show --squad web --json > saved.json
op=$(alma legion deploy --squad web --new "Rework the login flow" --json | jq -er '.op.id')
printf '%s\n' "$op"
```

- A graph has 1–64 nodes. Each needs a unique `id`, a `unitId` and a
  `title`. A node normally inherits its unit's agent and model. An optional
  `agent` can select another supported executor. The `swarm` flag gives
  the member permission to delegate where the environment supports it.
  Use `x` and `y` to retain a hand-arranged layout.
- The commander can have one root node, which runs in the commander's
  chat. With no such node, the commander still coordinates the operation.
  A member assigned multiple jobs handles one at a time. Unknown endpoints,
  self-loops, duplicate edges and cycles are rejected.
- `set` saves the graph and selects it. Passing an edited `show --json`
  document back to `set` preserves its `updatedAt` revision check. If the
  squad has changed, fetch the current document and reconcile the edits.
  `alma legion formation relay --squad web` keeps the graph for later.
  Use `formation graph` to select the saved graph again.

### Running and reviewing a graph

Each deployment snapshots the nodes, edges and resolved assignments.
Standing orders still apply. When briefing confirmation is enabled,
dispatch waits for Go. The scheduler checks each node's own inputs and
reserves its attempt before opening a Lead child. An independent branch
can advance while work elsewhere is waiting for review.

Each brief includes approved inputs from the node's direct predecessors.
Long inputs are excerpted. Read the full results with
`alma legion graph status --op "$op" --json`.

A member can submit a result while its conversation is still active.
If that member has several assignments, `finishing: true` on an approved
node means Legion is waiting for the current turn to end. Other members
can use the approved result immediately. Check the member's chat for a
pending question if the next assignment stays blocked.

```sh
alma legion graph status --op "$op" --json
alma legion graph ready --op "$op"
```

Members submit their own work. The following examples assume that `web`
is on attempt 1. Use the attempt from `status` each time. The CLI can
infer the operation in its conversation. In another terminal, pass `--op`.

While the node is running, put the result in `web-result.json`. It can be
a JSON string, object or array up to 32 KiB. Summarize large deliverables
and include their paths. Submit once the work is ready for review.

```sh
alma legion graph submit web --op "$op" --attempt 1 --file web-result.json
```

The node stays in `review` until the commander or user checks the result.
If it meets the requirements, approve it.

```sh
alma legion graph approve web --op "$op" --attempt 1
```

If the review or a later test finds a defect, request changes while the
operation is active. Members cannot approve or return work even with `--op`.

```sh
alma legion graph rework web --op "$op" --attempt 1 --why "Handle an expired token"
```

In the operation panel, select a node in the diagram or the list to see
its instructions, deliverable and attempt. Open the member's chat, copy
an accepted input or jump to its source. Reviewers can submit a verified
result, approve it or request rework with a reason. If the commander
reaches Lead's 60-thread limit, archive finished threads with
`alma lead archive <n>` from the commander's session and retry the node.

Reworking an approved node invalidates its downstream attempts. In this
example reworking Web keeps the API approval, while Integration and Review
must use fresh inputs. If Legion cannot verify that the previous worker
has stopped on a disconnected local Herdr, the operation pauses. Reconnect
Herdr and resume to repeat the check before launching a replacement.
A paused operation starts no new work. After the last approval, use the
usual debrief and objective checks. An incomplete
graph cannot win, but can still be explicitly ended. Once the operation has
ended, `alma legion lesson luna "Check expiry" --op "$op"` records a lesson
for the deployed unit with callsign `luna` without reopening its work.

The routes under `/api/legion/graph` use the usual Legion error shape.

| Method and path | Input | Result |
| --- | --- | --- |
| `GET /api/legion/graph` | `squad` or `cwd` | Saved graph, formation, revision, validity and preview levels |
| `POST /validate` | `{squad, graph?}` | Checks a draft or the saved graph without changing it |
| `POST /set` | `{squad, graph, updatedAt?}` | Validates, saves and selects the graph |
| `GET /status`, `GET /ready` | `op` or conversation `ref` | Operation state, graph snapshot, ready IDs and completion flag |
| `POST /submit`, `POST /approve`, `POST /rework` | `{op, node, attempt?}`, plus `result` for submission or `why` for rework | Updated operation graph |

## The scaffold (one click)

`POST /api/legion/scaffold {projectId|cwd, template}`, or
`alma legion init [--template …]`, reads the project and makes its squad:

- **Areas**: its packages and top-level dirs, with their test commands and
  how many files changed in the last 30 days.
- **Agents**: the coding agents that are installed (Alma when there are none).
- **Computers**: the computers it can use.

| template | formation | slots |
| --- | --- | --- |
| `standard` | pincer | commander (Alma), scout, one engineer per busiest area (at most 3), reviewer |
| `light` | cover | commander, one engineer on the whole project, reviewer |
| `assault` | race | commander, three engineers on the same task, reviewer who picks the best |

The reviewer uses a different agent from the first engineer so that it
cross-checks the work. The objectives are every area's test command.

A squad keeps `scaffold` (template, recruits, scan) while it is fresh. In that
state it can be re-templated (scaffold with `squad`) or undone
(`POST /api/legion/undo`), which removes the squad and the recruits it brought.
Editing it by hand, or deploying it, makes it a normal squad; after that a
scaffold call answers 409.

## Operations

- `POST /api/legion/deploy {squad, task}` starts an operation. The commander's
  agent determines whether the brief goes to a new Alma chat or a Herdr pane.
  The response includes `{op, lead, brief}` and a `threadId` for a new Alma
  chat. The CLI uses the current conversation as commander unless you pass
  `--new`. Only one operation per squad can be active, so a second deploy
  answers 409.
- `POST /api/legion/debrief {op, signoff?, end?, lost?}` runs the objectives in
  their directories.
  - To win, all objectives must pass. A squad with no objectives or with
    `signoff` enabled also requires the reviewer's approval. Once given,
    include `--signoff` in the debrief. A win updates each member's record,
    names an MVP and reports promotions.
  - If any fail, the operation stays active and the failures are reported.
  - `end` closes it as **ended**: stopped by hand, neither won nor lost, so
    it leaves the win rate alone. `end` with `lost: true` closes it as **lost**.
  - The four original formations record rework with `--rework CALLSIGN`
    or `alma legion lesson`. For an active graph use `alma legion graph rework`.
- Every change broadcasts `legion_changed` on `/ws/threads`, and clients
  refetch.

Objectives must stay inside the project: `dir` is relative and may not
contain `..`.

## The battle

The four original formations use two phases (`op.phase`):

1. **briefing**: the scout reads the code (`alma legion scout`), and the
   commander files a plan of rounds and conflicts (`alma legion plan`). When
   the squad confirms briefings (the default), nobody but the scout may start
   until the user says go (`POST /api/legion/confirm`). A `scoutOnly`
   operation stops here.
2. **battle**: the rounds. The commander starts each member with
   `alma legion spawn <callsign>`, which runs a Lead child with exactly that
   unit's agent, model and computer (`base`), titled `<Callsign>: <what>`.

Every 4 s the service reads the commander's Lead children and moves each
member through `pending → starting → working ⇄ needs_you → done`
(also `idle`, `error`, `stopped`, `missing`, `withdrawn`), keeping a
timeline of segments (`work`, `wait`, `rework`). A member that starts
waiting on the user raises an **ask** (`auto: true`) and a phone push. Every
30 s it adds up the spend: Alma threads from `usage_records`, local herdr
panes from their session files. Over the budget, the squad is paused and the
user is asked (`kind: "budget"`, options `raise` / `end`), or not, as
`orders.overBudget` says.

What the user (desktop panel, phone) and the service tell the commander
arrives as one message wrapped in `<legion-op id="…">`. Messages for a busy
commander wait and go together when it is free.

### The board

`op.board.regions[]`: the project's folders as hex regions
(`{dir, kind, churn, cells: [{q, r}], scouted, owner?, state, progress,
objective?, tests?}`). Axial hex coordinates; the busiest folder sits at the
centre. `state` is `idle`, `active` (its owner at work), `taken` (changed and
its tests reported passing) or `conflict`. `progress` is 0..1 of its cells
taken. Unscouted regions are drawn hatched.

### Routes for clients

All answer an `OpView` unless noted:
`{op, squad: {id, name, formation, cwd, orders, signoff, objectives}, progress: {callsign: 0..1}}`.

| Route | Body | |
|---|---|---|
| `GET /api/legion/active` | | `{ops: OpView[]}`: every active operation (the chat's squad bar). |
| `GET /api/legion/op` | `?op=ID`, `?lead=REF` or `?ref=REF` | The operation by id, by its commander, or by a commander or member conversation. 404 when none. |
| `POST /api/legion/confirm` | `{op, choices?: {conflictId: choice}}` | The go on the briefing. |
| `POST /api/legion/resolve` | `{op, conflict, choice}` | A choice is `owner:<callsign>`, `first:<callsign>` or `ignore`. |
| `POST /api/legion/answer` | `{op, ask, answer}` | An answer: one of `ask.options`, or free text. |
| `POST /api/legion/order` | `{op, callsign?, text}` | An order to a member (straight to its conversation) or, with no callsign, to the commander. |
| `POST /api/legion/swap` | `{op, callsign, model}` or `{op, callsign, unit}` | Another model, or another unit in its place. |
| `POST /api/legion/reinforce` | `{op, callsign, unit?}` | A second engineer beside it (the best free one, or a new recruit). |
| `POST /api/legion/withdraw` | `{op, callsign}` | Takes it out. |
| `POST /api/legion/pause` | `{op, paused}` | Holds the squad, or lets it go on. |
| `POST /api/legion/retry` | `{op, callsign}` | Its part again (after a failed debrief). |
| `POST /api/legion/followup` | `{op, kind: "merge" \| "retro"}` | `{ok}`. Asks the commander to land the branches, or for a retrospective. |
| `POST /api/legion/perk` | `{unit, choice}` | A unit: the promotion's ability picked (`choice` = an option id, or `skip`). |
| `POST /api/legion/unit/export` | `{unit}` | The unit as a file. |
| `POST /api/legion/unit/import` | `{unit: file}` | A new unit with that make-up and record (a free callsign). |
| `GET /api/legion/bases` | | `{bases: Base[], weekCost, ops: [{id, task, state, at, bases, cost}]}`. |

`op` fields a client draws: `phase`, `paused`, `round`, `rounds[]`
(`{title, tasks: [{callsign, what, area?, base?, est?}], maxRework?}`),
`members[]` (`{callsign, unitId, role, agent, model?, ref?, n?, state, area?,
base?, round?, segments[], cost, reworked?, reinforces?}`), `asks[]`
(`{id, from, text, options[], at, answer?, answeredAt?, auto?, kind?}`; open
ones have no `answeredAt`), `feed[]` (`{at, kind, who?, text, ask?, data?}`,
newest last), `conflicts[]` (`{id, path, callsigns, choice?}`), `estimate`
(`{minutes, cost, spread}`), `cost`, `scouting`, `mvp`, `mvpWhy`,
`changes`, `debriefs`, `state`.

A `legion` phone push carries `alma.kind = "legion"`, `legionOp`, and
`legionAsk` for a question; `threadId` is the commander's conversation (an
Alma thread id, or `herdr:<pane>` with `paneId`), `lead` its Lead ref.

### Units

Besides `stats`, a unit carries `skills[]`, `abilities[]` (`{id, text, rank,
at, from}`, picked at promotions), `lessons[]` (from reworks, carried into
its briefs), `pendingPerk` (`{rank, opId, options: [{id, text, from}]}`
waiting for the user), `history[]` (its last 40 operations) and `origin`
(the conversation it was made from). The roster's `UnitView` adds `record`
(`{rate, reworkRate, medianMinutes, costPerOp}`), `support` (the units it
fought beside: `{callsign, ops, wins, link}`; `link` = a strong pair) and
`busy`.

### Bases

Each computer is a base: `{id, label, state, local, cores?, load?, memUsed?,
memTotal?, tools?, slots, busy}`. `slots` is how many agents it runs well
(half its cores, 2 to 8); `busy` those of ours at work there. With
`orders.base = "auto"`, deploy sends each engineer to a base that has its
region's toolchain (Xcode work only where `xcodebuild` is), then the idlest.

## Desktop

The page lives on `/agents/legion`. It is reached from:

- The **Legion** icon at the foot of the herdr sidebar, after Boards.
- **Legion** in the Alma pen's right-click menu.
- **Legion** in the command palette.

What the page shows:

- **With no squads:** the project, which defaults to the one the person was
  in, with Assemble (the standard scaffold) and Start blank.
- **With a squad:**
  - The header: the squad switcher (with New squad), the formation, Deploy,
    and a More menu with Refresh and Delete.
  - A fresh scaffold's bar: what it was assembled from, a
    Standard/Light/Assault segmented control and Undo.
  - The active operation: Open commander, End, and Debrief (or Sign off when
    the squad has no objectives).
  - The members as cards, then the objectives, the orders and the roster.

A server without `/api/legion` (an older Alma) hides the entry.
