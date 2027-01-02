---
title: Lead
description: One chat that plans and directs, while Claude Code, Codex, pi and other agents do the work in chats of their own, on this computer or another. How Alma's Lead works, and how to hand a chat over to another agent word for word.
---

# Lead

A big piece of work rarely fits in one chat: the context fills up, and you end up copying text from one agent to the next. With **Lead**, one chat does the directing. You tell it the goal; it splits the work, starts a chat for each part, follows up, reads the results and tells you where things stand. You talk to one chat instead of five.

The chats it starts are called **threads**. Each one is an ordinary chat with its own context: you can open it, read along and write to it yourself. A thread can be Alma's own agent, or Claude Code, Codex, pi, omp, Amp, OpenCode, Devin, Hermes, Antigravity, Grok Build, CodeBuddy Code or Dim in [herdr](/features/herdr).

## Start one

- **A new chat**: right-click the new chat button on the desktop and choose **New lead**. On the phone it is **New Lead** in the new chat menu.
- **A chat you already have**: switch on **Lead mode** in its menu. This works for Alma chats and for agents in herdr on this computer, so a Claude Code you are talking to can direct Codex.

Then describe the goal. You can say who should do what, or leave that to the lead:

> Get the release out. Let Codex fix the failing upload test, let Claude Code write the release notes, and have a third one check both.

In Lead mode the lead only directs. Alma's own agent, Claude Code, Codex and Grok Build can't edit files or run programs in it; other agents are told not to. Codex asks you once to trust Alma's hook, and until then it is only told as well.

## Follow along

- Above the message box is a line with one dot per thread, such as **3 threads · 1 needs you**. Click it for the list: each thread's agent, its computer, its state and its last reply.
- When a thread stops, the lead hears of it by itself and decides what comes next. It asks every thread to say what it changed and what it checked, and sends back one that didn't.
- When a thread needs *you*, its question or approval shows in the list, and you answer it there.
- A thread that opened a pull request shows whether it is in review, merging or done. If CI fails, the failure goes back to the thread, up to three times, and only then do you hear of it. You can turn that off in **Settings › Git**.

All of this is on iPhone and Android too.

## On several computers

A lead can start threads on your other computers, as long as they are [added to Alma](/features/herdr#other-computers): "run the Windows tests on the PC". The code and the agent stay on that computer, and the thread is listed beside the others with the computer's name.

## Hand off a chat

**Hand off…** in a chat's menu lets another agent, or the same one on another computer, carry on with it. Use it when a chat is getting long, when an agent is out of quota, or when you want a second opinion.

- The next agent gets the **last messages word for word**, a summary of what came before them, and your note. It can look up the rest of the chat itself.
- The two chats stay linked: **Continued in…** and **Continued from…** at the top take you from one to the other.
- **Hand it back**: choose **Hand off…** again, and the linked chat is there under **To**. It carries on where it was, with what was said since. So one agent can write, another review, and the first one fix, without you copying anything.

## Which one to use

| You have | Use |
| --- | --- |
| A goal, and you want to talk it through with one chat while it is done | **Lead** |
| A list of separate tasks, each waiting for your review | [Boards](/features/legion#boards) |
| One big task for a standing squad with roles, a budget and a plan you confirm | [Legion](/features/legion#legion) |
| One chat that another agent should carry on with | **Hand off…** |

## From the command line

Agents know how to do this themselves, so you can simply say "start a Codex on this and wait for it" or "hand this to Claude Code". It works in a terminal as well:

```sh
alma lead help
alma lead spawn --agent codex "Fix the upload test" "It fails on CI since Monday"
alma lead status
alma lead handoff --to claude "Review this, don't change anything"
alma lead handoff --to back "Three remarks, all in the last message"
```

## Questions

**Does the lead see everything its threads do?** It gets each thread's last reply and can read more when it needs to. The threads' own conversations stay in their own chats.

**What happens when I switch Lead mode off?** The threads stay and go on working. The chat can edit files and run programs again.

**Does it cost more?** Every thread is an agent at work and uses its own tokens. For a small task a plain chat is enough.
