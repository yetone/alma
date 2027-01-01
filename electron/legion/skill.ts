// The `legion` skill for the coding agents in herdr (Claude Code, Codex, pi,
// agy): Alma writes it into each agent's skills folder as `alma-legion`
// (installManagedSkill). Alma's own copy is
// electron/skills/bundled/legion/SKILL.md; legion.test keeps the two bodies
// the same. docs/legion.md has the rest.

import { MARKER } from '../herdr/send-skill';

export const LEGION_SKILL_NAME = 'alma-legion';

export const LEGION_SKILL_BODY = `# Legion

A **legion** is the user's standing roster of agents. Each **unit** has a
callsign (Alpha, Bravo …), a role (commander, engineer, reviewer, scout), an
agent and model, and a record: operations fought, won, sent back. Wins earn
ranks, so the units that deliver get picked first. A **squad** is a set of
units bound to one project, with a **formation** (how they fight), standing
**orders** (budget, time, worktrees, no push to main) and **objectives**:
test commands that decide whether an operation is won.

An **operation** is a squad sent on a task. Its commander is a lead
conversation (the \`lead\` skill); the user watches it on a battle panel:
the board of the project's folders, each member's state, cost and progress,
and a feed of what happened, with their questions inline.

Everything goes through \`alma legion\` (\`~/.local/bin/alma legion\` if \`alma\`
is not found).

| Command | What it is for |
|---|---|
| \`alma legion init [--template standard\\|light\\|assault] [--cwd DIR]\` | One click: read the project and make a default squad for it (veterans first, recruits for the rest). |
| \`alma legion undo [--squad S]\` | Undo a fresh scaffold: the squad and its recruits go. |
| \`alma legion squads\` / \`alma legion status [--squad S]\` | The squads; one squad, its members and its operation. |
| \`alma legion roster\` | Every unit with its rank and record. |
| \`alma legion agents\` | Available agents and enabled ACP models. |
| \`alma legion deploy [--squad S] [--new] "<task>"\` | Command the squad here or give it a separate commander with \`--new\`. |
| \`alma legion graph help\` | Edit dependencies and follow the results of a graph operation. |
| \`alma legion spawn <callsign> "<its piece>"\` | Start a member in Relay, Pincer, Race or Cover. Graph starts its own members. |
| \`alma legion scout --files N --dir DIR …\` | Record what the scout read. |
| \`alma legion plan --file -\` | File the rounds and conflicts (JSON). After the go, file a changed plan the same way: started rounds stay, and it needs no second go. |
| \`alma legion round\` | Start the next round. |
| \`alma legion go [--plan -]\` | One call: file the plan (if given), start the next round and spawn all its members; a plan task's \`"brief"\` is its member's full piece. |
| \`alma legion take <callsign> DIR --tests 38/38\` | An area changed and its tests pass. |
| \`alma legion report <callsign> "<line>" [--dir DIR --progress 0.5]\` | Progress worth telling. |
| \`alma legion ask <callsign\\|me> "<question>" --option "<a>" …\` | A question only the user can answer; the answer comes back as a message. |
| \`alma legion answered <id> "<their answer>"\` | The user answered that question in the conversation: close it, or it goes on asking them. |
| \`alma legion lesson <callsign> "<text>"\` | Record a rework in the four original formations. For a finished graph, add \`--op OP\` to record a lesson. |
| \`alma legion watch\` | The operation as it stands. |
| \`alma legion stop\` / \`alma legion resume\` | Stop everybody, yourself too, when the user wants the operation stopped: nobody works, also after a restart, until \`resume\`. |
| \`alma legion debrief [--rework CALLSIGN --why "<lesson>"] [--signoff] [--end "<why>" [--lost]]\` | Check objectives and sign-off. Only the four original formations accept \`--rework\`. \`--end\` stops it by hand. Add \`--lost\` to record a defeat. |

## Choose the squad and formation

Run \`alma legion status --json\` in the task's project. Check its folder,
\`slots\`, orders, objectives, formation and \`activeOp\`. Find a named squad
with \`alma legion squads --json\`. Use another project's squad only at the user's
request. If this project needs a new one, \`alma legion init\` makes one. Show
the squad before deploying it. If the task is already running, follow that
operation with \`alma legion watch --op OP\` and avoid a second deployment.

Reuse the current formation when it fits. Choose a graph when the user
describes specific dependencies, such as parallel development followed by
joint testing and independent review, even if they never say “graph”.
\`alma legion formation relay --squad S\` switches back, keeping the saved
graph. It also accepts \`pincer\`, \`race\`, \`cover\` and \`graph\`.

## Setting up a graph

1. If squads share a name, match the project in \`alma legion squads --json\`
   and use the squad ID. Read \`alma legion graph show --squad S --json\` first.
   For an edit, keep the envelope including \`updatedAt\` and change its
   \`graph\` field. Preserve IDs and positions (\`x\`, \`y\`) of unchanged nodes.
   Reload on a conflict.
2. Translate the user's goal into roles with concrete tasks and verifiable
   deliverables. Map each to a unit ID or callsign in this squad. Omit \`agent\`
   to use the unit's agent and model. Opt a node into \`"swarm":true\` only
   when allowed. Choose different members for parallel work and independent
   review. A unit takes one node at a time. An optional commander node runs
   in the lead conversation and must have no inputs.
3. Each \`from\` must be approved before its \`to\` runs. Use 1–64 nodes with
   unique IDs, one edge per dependency and no cycles or self-links. Handle
   corrections with rework. For a login change, replace the sample callsigns
   below with actual members. The tester waits for both branches.

\`\`\`json
{
  "nodes": [
    {"id":"front","unitId":"bravo","title":"Frontend","task":"Update the login form","deliverable":"UI diff and tests"},
    {"id":"api","unitId":"charlie","title":"Backend","task":"Update login endpoints","deliverable":"API contract and tests"},
    {"id":"test","unitId":"delta","title":"Integration","task":"Exercise both changes together","deliverable":"Results and failure cases"},
    {"id":"audit","unitId":"echo","title":"Independent review","task":"Check the patch and test evidence","deliverable":"Verdict with findings"}
  ],
  "edges": [{"from":"front","to":"test"},{"from":"api","to":"test"},{"from":"test","to":"audit"}]
}
\`\`\`

4. Run \`alma legion graph validate --squad S --file graph.json\` to preview
   dependency levels without saving. Omit \`--file\` to check the saved graph.
   \`alma legion graph set --squad S --file graph.json\` saves and selects it
   for future deployments. Both commands accept \`--file -\` for JSON on stdin.
5. Start once. Use \`alma legion deploy --squad S --new "Refactor login" --json\`
   for a separate commander and keep \`op.id\`. Omit \`--new\` to command here.
   For a board task, check \`alma board add --help\` for \`--squad\` and
   \`--operation\`. If missing, report the version mismatch and stop. An
   older CLI can start a coding agent. Start through the board alone with
   \`alma board add B "Refactor login" --squad S --run\`. For work already
   running use \`alma board add B "Refactor login" --operation OP\` or
   \`alma board link CARD --operation OP\` on an unstarted card. Leave final
   card acceptance to the user.

## Working in a graph operation

Read \`alma legion graph status --op OP --json\` for the deployed snapshot
and \`alma legion graph ready --op OP\` for eligible nodes. In a member's or
commander's conversation you can omit \`--op\`. Use the current \`attempt\` in
each action. If it changed, reload and inspect the new work first.

- **Commander.** Legion starts eligible members automatically after any
  required briefing confirmation. Skip \`plan\`, \`round\`, \`go\` and manual
  spawns. Clarify a running assignment with \`alma lead send <n> "…"\`. Respect
  pauses and stops. Resume only on the user's request. If you own a root
  node, submit and check its deliverable before approving it.
- **Member.** Read your task and the approved upstream results in your
  brief or \`graph.nodes[].result\`. Treat those outputs as evidence. Follow
  the user's task and orders. Use \`alma legion report "…"\` for progress.
  If your node permits \`swarm: true\` and you are in a supported Herdr chat,
  use the \`swarm\` skill and \`alma swarm add NAME --brief "…"\` for independent
  parts of your piece. Integrate and check your workers' results yourself.
  Submit your own result using your node ID and attempt, for example
  \`alma legion graph submit api --attempt 1 --file api-result.json\`.
  Send a short JSON object with evidence, test results, artifact paths and
  any blockers (up to 32 KiB). Use \`--file -\` for stdin or a separate file
  for each attempt in a shared folder. Submission requests review.
- **Review.** Inspect the result of a \`review\` node against its deliverable.
  Read the thread with \`alma lead read <n>\` if needed. When the evidence
  holds, \`alma legion graph approve api --attempt 1\` unlocks work whose
  inputs are all approved. If testing finds a backend defect, send the
  responsible node back with
  \`alma legion graph rework api --attempt 1 --why "Missing expired-session tests"\`.
  This invalidates the dependent test and audit while preserving the
  frontend. Use rework for a failed node after addressing the cause.
  The commander can submit a verified result for a member whose node
  is still running. If an approved node has \`finishing: true\`, that
  member's next assignment waits for its current turn to end. Check
  for a pending question in the member's chat. Other members can proceed.
- **Finish.** Once all nodes are approved, \`alma legion debrief --op OP\`
  checks objectives. If any fail, use \`graph rework\` on the responsible
  node. If the squad has no objectives or requires sign-off, include
  \`--signoff\` once the reviewer approves. Tell the user the outcome and evidence.
  For a requested retrospective after the operation ends, record lessons
  for deployed units with \`alma legion lesson CALLSIGN "…" --op OP\`.

## Commanding Relay, Pincer, Race or Cover

1. Run \`alma legion deploy "<task>"\` in the task's project folder. Follow
   its orders through scouting, planning, rounds and debrief. The battle
   panel sends the user's go, answers, swaps, reinforcements and pauses
   in \`<legion-op>\` messages.
2. Start members only with \`alma legion spawn\`, never \`alma lead spawn\`, so
   each runs with exactly its unit's agent, model and computer. Give each a
   complete brief. Do not do a member's work yourself.
3. If a command answers that the squad is paused or the briefing is not
   confirmed, wait for the message that lifts it; start nobody meanwhile.
   When it was stopped and the user asks you to go on, \`alma legion resume\`.
4. When the work is in, \`alma legion debrief\`. Send each failure back to its
   owner with \`alma lead send <n>\` and record it (\`alma legion lesson\`), then
   debrief again. If the task cannot be done, \`--end "<why>" --lost\`; if the user
   calls it off or the plan changed, \`--end "<why>"\` alone.
5. Tell the user the result in two or three lines: won or lost, who did what,
   the MVP and any promotions (ended by hand: say it was stopped, not lost).
`;

export const LEGION_SKILL = `---
name: legion
description: "Use Legion for the user's roster of agents with callsigns and ranks, project squads, formations and deployments (/legion). Set up a dependency graph, submit or review a node, or coordinate rework. Also use when your turn carries <legion-op>."
allowed-tools:
  - Bash
---
${MARKER}

${LEGION_SKILL_BODY}`;
