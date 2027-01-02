---
title: Boards & Legion
description: Write tasks as cards and let agents do them, or send a standing squad on one big task. How Alma's boards and Legion work, with pictures, and when to use which.
---

# Boards & Legion

When one agent isn't enough, Alma has two ways to use several:

- **Boards**: you have a list of separate tasks. Each card is done by one agent and then waits for your review.
- **Legion**: you have one big task. A squad splits it up: one member plans, some write code, one reviews.

Both are icons at the bottom of the agents sidebar, beside Settings (⌘⇧A on a Mac switches to it).

## Boards

![A board's four columns: To do, In progress, Review, Done](/legion/en-board.png)

1. Click **Boards**, make a new one, and pick its project folder and the agent it uses by default.
2. Add cards to **To do**. The title says what to do, the details say how. You can attach pictures and files.
3. Drag a card to **In progress**. Alma opens a new chat for it and sends the title and details as the task.

From then on the card moves by itself:

| Column | When a card is here |
| --- | --- |
| To do | Not started |
| In progress | Its agent is at work. When it waits for your answer, the card says **Needs you** |
| Review | Its agent stopped. The card shows its last reply |
| Done | You accepted it. Only you move cards here |

If something is missing, send the card back with a note, and the same agent carries on.

With **Auto-run** on, the top card in To do starts by itself. A new board runs up to 5 cards at once. You can change that in the board's settings, or turn it off so that cards start only when you move them. If cards in one repository get in each other's way, turn on **A Git worktree for each card** under Advanced in the board's settings, and each card works in a worktree and a branch of its own.

### Autopilot

Press **Autopilot** on a card and its agent works in rounds. After each round Alma runs the check itself and decides by the result, not by what the agent says. Follow it under **Runs** on the board.

**What counts as passing**

- With only a verification command: the run ends when the command passes (exit code 0) and fails once the change is taken away. With several parallel branches, the first one to get there wins.
- With a **target metric**: each round is compared with the best so far. A better one is kept, a worse one goes back to the last kept version, until the target is met or a limit is reached.
- With **independent code review** on, another model has to approve the change too.

#### When the check is too easy

A command that passed before the change says nothing by passing after it. So when the command passes, Alma takes the change away, leaves only the tests and the check's own files, and runs it once more:

- **It fails now**: the command does test this change, and the run ends.
- **It still passes**: the check asks for nothing, for example because it runs old tests that were always green, or because a test or the check script was loosened. That is not a finish. Another model compares the change with the task, even when independent code review is off. If it says no, the agent goes on; if no model can answer, the run stops and waits for you.

The agent knows this from the start, so it adds a test that fails without its change. The command runs one extra time, only in the round that passes. Cards with a target metric are not affected: they are compared with the result before the change anyway.

#### When the branch moves on meanwhile

Two changes that pass alone can still break together, for example when both touch the routes, a global setting, or the database schema. So if your project's current branch got new commits while the card was running, a change that passes is merged with them in the card's own worktree, and the command runs once more. Your branch is not touched.

- **It fails**: the agent gets the log and the files that changed meanwhile, and goes on. If the same commit turns its work down three times in a row, the run stops and waits for you.
- **There is a conflict**: the run stops and waits for you, and names the files.

Cards that you haven't merged yet are not on the branch, so this step can't see them. After you merge, Alma checks the project once more whenever the result differs from what was verified, and tells you if it fails. Cards with a target metric get only this check after merging.

A finished card stops in **Review**. You press merge or open a PR; Alma never merges by itself.

With the check set to **AI Auto**, Alma picks a command from your project and the task, and tries it once before using it. With **Custom** you write it.

#### Frozen paths

Frozen paths are files the agent must not edit, so that it can't "pass" by changing the tests or the check itself. Set the card's check to **Custom** to see the field. For example:

```
*_test.go, **/*_test.go, scripts/verify.sh, go.mod
```

- Separate them with commas. Paths start at the top of the repository. `*` matches any name in one folder level, `**` any number of levels. So `*_test.go` covers only the test files at the top, and `**/*_test.go` those in every folder.
- A round that touches a frozen file fails at once, before the check runs. The edit is not undone for the agent: it is told which file it was, and no later round counts until it has put the file back.
- **Nothing is frozen unless you say so.** If you wrote your own check script, freeze the script too. With AI Auto, the AI may freeze the tests when the task is about performance; don't count on it for other tasks.

#### When it stops by itself

| Limit | When left empty |
| --- | --- |
| Attempts | 30, all parallel branches together |
| Cost | $20, estimated at API prices; 0 for no limit |
| Time | No limit |

It also stops and waits for you when every branch has failed 5 times in a row.

## Legion

Legion is a standing roster of agents. Each has a name, a role and a record. A few of them make a **squad**, which belongs to one project.

### Build a squad

![A squad: its members, formation, standing orders and objectives](/legion/en-squad.png)

Click **Legion**, choose the project, and click **Assemble**. The folder of an agents' workspace can be chosen too: Alma adds it as a project. Alma looks at the project's folders, the agents you have installed and how its tests run, and puts a squad together. To do it yourself, choose **Start blank**. The **+** beside the squad's name makes another one.

There are four roles:

| Role | What it does |
| --- | --- |
| Commander | Plans, hands out tasks, merges the results |
| Scout | Reads the code before anyone starts |
| Engineer | Writes code |
| Reviewer | Checks the changes, signs them off or sends them back |

The **formation** is how they work together:

| Formation | How it goes | Good for |
| --- | --- | --- |
| Relay | One engineer at a time; the next starts when the last one's work is checked | Tasks that depend on each other |
| Pincer | Split by folder, every engineer at once, one review at the end | A big task that splits into parts |
| Race | Every engineer does the same task and the reviewer keeps the best | Hard problems with no clear answer |
| Cover | One step, one check | Changes that must not go wrong |

**Standing orders** are the rules for every operation: the budget ($20 for a new squad), the time limit, a worktree for each member, never pushing to main. Every member gets them with its task and the commander has them in front of it for the whole operation. Change them while a squad is out and it is told at once. **Objectives** are the commands that decide whether the work is done, such as `go test ./...`.

In the **Barracks**, click a member to change its name, role, agent or model. Names can be in any language.

### Deploy

Click **Deploy** at the top right and write the task. First comes the **briefing**:

![The briefing: the map, a plan in three rounds, and one conflict](/legion/en-briefing.png)

Once the scout has read the code, the commander shows its plan: the rounds, who does what, and roughly how long it takes and what it costs. When two members would change the same file, it is listed as a conflict and you decide who gets it. Until you click **Go**, nobody but the scout does anything; the squad bar says **To confirm** as long as the plan waits for you. You click it once: when the plan changes during the battle, the rounds that have started stay and the commander carries on with the new plan.

### During the battle

![The battle: rounds, the map, each member's state, and a question waiting for you](/legion/en-battle.png)

- Each area on the map is a folder. A dashed one is being worked on, a filled one is done and its tests pass.
- Questions from the squad come first, above the map. Click an answer or write your own; there is no need to look for a chat. If you already answered in the chat, close the question with **×**.
- When a member's own agent waits for you, to approve a command for example, the button in the squad bar takes you straight to that chat.
- Click a member to open its chat, give it an order, swap it, send reinforcement or withdraw it. The field at the bottom writes to the commander.
- **Stop all** ends everyone's current step at once. Nobody works again until you press **Resume**, also after Alma was closed and opened. Stop in the commander's chat does the same.
- **Pause all** beside it lets everyone finish their current step first. **End** closes the operation.
- When the cost goes over the budget, the squad stops and asks you. Raise the budget there or in the standing orders and it carries on.
- When nobody is at work and the operation is not over, Alma reminds the commander after three minutes. If it still does not carry on, you get a message.

A member that finishes or gets stuck reports to the commander. In the chat such a report is a small pill, for example "Bolt: the export button · Done". Click it to read what it says.

### Debrief

Click **Debrief** and Alma runs every objective. If all of them pass, the operation is won and goes on each member's record. If some fail, the operation goes on and you see which ones.

Members who keep winning are promoted, from Recruit up to Colonel. With a promotion you pick an ability for them, and lessons from work that was sent back go into their next briefing. New squads take veterans first.

## On your phone

Boards and Legion are on iPhone and Android too: see who is in an operation and which round it is in, answer questions, pause, or send a squad you already have on a new task. Building and editing squads is done on the computer.

## From the command line

Agents know both, so you can simply say "put this on the board" or "send the squad on this". They work in a terminal as well:

```sh
alma board help
alma legion init                      # a squad for the project in this folder
alma legion deploy "Export invoices as PDF"
alma legion status
```

## Questions

**Can I use both in one project?** Yes. They don't affect each other.

**Can a squad do two things at once?** No, a squad has one operation at a time. Make another squad if you need one.

**Does it cost a lot?** Several agents at work use several agents' worth of tokens. For small tasks, a board or a plain chat is enough. Before you use Legion, set the budget in the standing orders.
