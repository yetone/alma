# Chats on another computer

The app shows a chat of another computer in two ways:

1. **Switched to that computer** (the computer menu). Every request goes to
   that computer's own Alma, through the pairing.
2. **In this computer's own list**, among the panes of a computer that is
   connected through Herdr Core (`hc machine add`). Its terminals come over
   hc, and the app talks to *this* computer's Alma. The pane is
   `hc:<machine>/t1` here and `hc:t1` there.

Both show the same chat, so both have to do the same. The rule: **the
computer a chat runs on answers for it.** Its Alma has the chat's folder, its
agent's files, its sign-ins, its schedule, its archive and its swarm. In the
second way this Alma asks that one, over the line hc already has. Nothing has
to be paired or opened for it, and nobody gets more than hc gives them now,
which runs any command there.

## Who answers: one table

`server-go/internal/herdr/farroutes.go` has a rule for every `/api/herdr`
route, and `TestFarRulesCoverEveryRoute` fails for one without. **A new route
needs a line there**, and the line is the decision:

- a chat's own (most of them): asked of the chat's computer, with the ids
  translated on the way there and back;
- `here("why")`: this computer's to answer, and why.

A read that can't be asked there is answered from what this computer can see,
as before there was a table, unless the rule says `need`. A write is done from
here only when that Alma surely never got it. After a timeout it may have, so
that is an error: nothing is done twice.

## Pieces

| Where | What |
|---|---|
| `faralma.go` | asks another computer's Alma: curl on its own loopback, run through hc |
| `farroutes.go` | the table, and the translation of ids |
| `farcall.go` | tabs, workspaces, worktrees and chats started or closed there |
| `farstate.go` | how that Alma lists its chats (status, title, account, what is scheduled), laid over this computer's reading of the terminal. Its `archive` is another one each time that computer's archive changed, and the count here is read anew |
| `farmerge.go` | the lists that hold every chat at once: archive, search, pull requests, goals |
| `farchat.go` | the page and the stream of a chat, its pictures |
| `farswarm.go` | swarms |
| `farprefix.go`, `farsockets.go` | the whole of that Alma's API and its sockets under `/api/herdr/machine-alma/<machine>/…`, for the dock: files, git, preview, terminal. Not for phones |
| `desktop-native/internal/app/hd_far.go` | the app's one way to a chat's computer, `artHdClient`: paired or connected, or one behind the other |
| `desktop-native/internal/app/out_there.go` | which of the files a chat names are there, for the Outputs panel |

In the app, ask `sel.far()` and `sel.computer()`, not `sel.Remote`: that one is
only the first of the two ways.

## What stays each computer's own

Pins, groups, the order of tabs, splits, mutes, "later", and what was read.
They say how somebody arranged their list, not what the chat is.

That a chat is through ("done": the dot, the notification) is what its own
computer says, and it is gone here once it was looked at here. A chat goes
from "working" to "done" with nothing in between, since a notification is
about that step. Asleep is what its computer says too: `farsleep.go` reads the
list there again as soon as the rows say that it changed.

## Without an Alma there, or with an older one

A computer with hc and no running Alma is shown as before: what the terminal
and the readable files tell, and a dock that lists and reads. It is asked
again after a while, and the rest comes by itself.

An Alma says in `/api/health` that it answers the others (`"far": 1`). One
that doesn't is from before this. It is asked for what it always had, and
never for the routes in `farNew` (`faralma.go`): an Alma hands a route it
doesn't know to its Node server, which may take many seconds to start only to
say no. **A new route that a chat waits for belongs in `farNew`**, with a
higher number to look for. Once that Alma is updated, an open chat goes over
to it by itself.

A computer on Windows counts as one without an Alma: hc runs cmd there, and
the question is asked in sh.
