# Swarm

A swarm is several coding agents, each in its own herdr chat, working on one
task through a shared board. One chat (the coordinator) splits the task and
briefs workers; workers do the pieces, ask, report `[done]`; the person
watches it all in Alma and can post too. It follows Antigravity CLI's
`/swarm` (its `native_swarm` skill) closely, on top of herdr panes instead of
in-process agents.

## Starting one

In a herdr chat with Claude Code, pi or Codex, type `/swarm <task>`. Alma
installs the `swarm` skill (`alma-swarm` in each agent's skills folder,
`electron/swarm/skill.ts`); it tells the agent how to run the swarm with
`alma swarm …`. The first `alma swarm add` makes that chat the coordinator.

Members run Claude Code, Codex, pi or CodeBuddy Code: the coordinator's own
agent unless `alma swarm add … --agent <name>` says another. A CodeBuddy Code
chat can be a member but has no `/swarm` of its own yet.

The skill stays out of `~/.agents/skills` (`skillStaysOut`): Antigravity CLI
reads that folder too, and with Alma's `swarm` there beside its own `/swarm`
it ran one or the other. An agy chat's `/swarm` is agy's own. That holds
through links too (`skillLandsOut`): an agent's skills folder that is
`~/.agents/skills` under another name gets no swarm (that agent goes without
Alma's, so agy keeps its own), and an agent's `alma-swarm` that is a link to
Alma's copy there is replaced by a copy of its own.

agy's own folders (`~/.gemini/skills`, `~/.gemini/config/skills`,
`~/.gemini/antigravity-cli/skills`; `agySkillDirs`) follow the same rule: a
copy of Alma's swarm there goes, whether a link or agy's migration brought it.

## Keeping the same coordinator chat

`alma swarm status` shows how many slots are in use. The default is **40
live members**, including the coordinator and helpers. A waiting, stopped
or `[done]` worker can be called back, so it still counts. `alma swarm kill
<name>` frees the slot immediately. There is no lifetime limit on workers.

The coordinator has three commands for an existing swarm. The corresponding
POST routes under `/api/herdr/swarm/` take the coordinator's `pane`, or
`as: "you"` with the swarm `id` or a member's `pane`.

| CLI | POST | Effect |
|---|---|---|
| `alma swarm limit 64` | `limit` with `{"maxMembers":64}` | Sets and returns `{"maxMembers":64}` for this swarm. An integer from 2 to 128, never below the current live count. |
| `alma swarm prune` | `prune` | Removes killed members from the roster and returns `{"pruned":["parser"]}` or `{"pruned":[]}`. No slots change. |
| `alma swarm reset [--force]` | `reset` with optional `{"force":true}` | Detaches the swarm, returning `{"ok":true}`. With live workers, returns 409 unless forced. Force closes their chats, not the coordinator's. |

Prune keeps the posts, graph history, plan and working copies. Old names
stay reserved so a new worker never inherits another's history. A helper
whose parent was pruned reports to its nearest remaining ancestor.

**End** marks the job done but leaves the swarm and its chats in place.
To start over, kill the workers you no longer need and run `alma swarm reset`,
or use `alma swarm reset --force` to close all workers at once. The next
`alma swarm add` in the same chat starts a fresh board with the default
limit and can reuse names. Reset renames `swarm.json` to `swarm.reset.json`:
the old swarm no longer loads, but its files stay in place, including
uncommitted changes in worktrees or clones under `work/`.
If herdr fails to close a pane, reset still detaches the board and tries
the other workers. A 502 `close_failed` lists the panes to check manually.

## Pieces

| Where | What |
|---|---|
| `electron/swarm/core.ts` | the board's rules, pure: addressing, members, plan, edges, stalls |
| `electron/swarm/swarm.ts` | `SwarmService`: storage (`<userData>/swarms/<id>/`: swarm.json, board.jsonl, plan.json), the doorbell (a post that names a member types it into their pane), the stall monitor, snapshots |
| `electron/swarm/routes.ts` | REST routes under `/api/herdr/swarm…` |
| `server-go/internal/swarm/` | the Go service, routes and board rules when Go runs herdr |
| `bin/alma` | `alma swarm add/post/read/wait/status/title/plan/model/kill/channel/limit/prune/reset` |
| `server-go/internal/server/lazy.go` | an active swarm keeps the Node server up |
| `desktop-native/internal/app/hdc_swarm.go` | the strip over the composer and the Swarm panel |
| `ios-native/Alma/Agents/AgentSwarm*.swift`, `android-native/.../agents/AgentSwarm*.kt` | the same on mobile |

## The board

A post is `{seq, agent, text, time, channel?, to[], all?, kind?, refs[]}`.

- `@name` wakes that member: the post is typed into their chat as a new
  message. `@web` also wakes a numbered group (`web-1`, `web-2`), `@all`
  everyone, `@#channel` everyone subscribed to it, `@you` the person.
- `#4` refers to post 4. `[done]` marks a member's piece finished (kind
  `done`); a brief is kind `brief`.
- Channels: `main` always; others are created, subscribed and archived with
  `alma swarm channel`.
- Members: `coordinator`, workers, and helpers a worker adds (their parent is
  that worker). `you` is the person, `monitor` the stall monitor.

### Stalls

When nobody has worked for 3 minutes (no member working or starting, no post
waiting to be delivered), the monitor posts a `stall` to the coordinator,
listing who waits and who is not done. Again no sooner than 10 minutes
later, at most 3 times until someone works again.

## The UI

GET `/api/herdr/swarm?pane=<pane>&etag=<etag>` returns the swarm a pane is
in — `{swarm:null}`, `{unchanged:true}`, or the snapshot (swarm, members,
the last 600 posts, edges, channels, plan). Clients poll it every 2 s while
the chat is open. The person acts with POST `/swarm/post {as:"you"}`,
`/swarm/kill {as:"you"}`, `/swarm/end`.

- **Strip** over the composer: a dot per member (working ones breathe), the
  title, who is at work, "Needs you", done/workers.
- **Overview**: the goal, progress, counts, the plan's threads and tasks,
  End swarm.
- **Board**: the posts, channel filters, a composer posting as `you`.
- **Members**: the tree, state, live activity, agent · model, posts, unread;
  open a member's chat, kill it.
- **Graph**: who mentions whom — edges thicken with posts and fade with age, a
  dot travels along each new one; Replay plays the board back.

Monochrome; the primary color only for what is about the person.
