# Inbox

The **inbox** is one list of everything that waits for the user: what they
have to **decide**, and what there is to **read**. It covers the Alma chats,
the personal bots and the coding agents in herdr, so nobody has to walk
through every chat to find the one that stopped.

The server works the list out (`server-go/internal/server/inbox.go`,
`server-go/internal/inbox/`). A client draws it and sends back what the user
did; it never decides on its own what belongs in it.

| Rule | Why |
|---|---|
| One row for each conversation | Three questions in one chat are one thing to go to. What a lead's threads ask is in the lead's row, each ask with the names on the way to it. |
| `decide` leaves when it is answered, turned down, or the agent moved on | Looking at a question does not answer it. |
| A reply leaves `review` when it is read; a pull request or a board card when it is merged, accepted or marked done | A reply asks for nothing else. Looking at a pull request does not merge it: one only looked at stays, quietly (`seen`), below the news and in no number. |
| The number on the tab is `decide` alone; `review` alone is a dot | A number that counts everything is soon looked at by nobody. |
| What the user sees is looked at again before an answer is sent | The agent may have been answered elsewhere, or ask something else by now: 409, with the list as it is. |
| Worked out when something changes, never on a timer | An idle Alma stays idle. |

## What is in it

| Group | `kind` | What |
|---|---|---|
| `decide` | `question` | A question an Alma chat, a bot or a coding agent asked with choices, or at the end of its reply in its own words |
| | `approval` | A tool that waits to be allowed |
| | `screen` | An agent in herdr that is blocked on a choice in its terminal |
| | `expired` | A question whose turn is over. The answer goes to that chat as a new message. An approval that ran out can only be looked at |
| | `legion` | What a [Legion](legion.md) operation's commander asks: a member's question, a budget that ran out |
| | `run` | A board card's autopilot run that stopped for the user |
| `review` | `reply` | A reply, or an agent's round, that finished and was not read |
| | `failed` | A turn that ended in an error |
| | `pr` | The open pull request of a chat that finished: its checks failed, it conflicts, changes were asked for, or it waits for a review or for the merge |
| | `card` | A board card in Review that an agent put there |

A chat's pull request and card are in the chat's own row: `kind` is the
first thing in it that waits (`reply` before `card` before `pr`), `pr` and `card` say the
rest. A card whose chat is gone has a row of its own, `card:<id>`. One that
another agent still checks (its run goes on) is not in the inbox yet, nor is
one that was put in Review by hand. Two chats on one branch: the pull request
is with the one that finished last.

Pull requests are asked for when a chat finishes, not on a timer of their own:
again while its checks run (after 1, 2, 4, 8, 15 and 30 minutes), every 15
minutes while it is open and in the inbox, and when its row is opened.
Those of an agent on another computer are asked for there, with that
computer's `gh`: a folder of the same name here is another one.

These rows don't come and go with every small thing. One that is in the list
stays while its checks run once more, while it can't be read, and while its
computer is away; and for two minutes after its agent went back to work, since
a task it left running wakes an agent many times an hour.

### A question in a reply's own words

An agent often ends its turn with "A or B? I'd take A" and waits, with no tool
in between. Such a reply is a decision, so its row is in `decide`, with the
question in a line and the answers it leaves open (`inbox_prose.go`):

- Only an unread reply that ends the turn is looked at, once: a quick look for
  a question near its end first, and only one that has any goes to the tool
  model (at most 3 at a time). What it found is kept in `attention_prose`, so
  neither a restart nor the next look asks again.
- The model says whether the agent really can't go on without the user. A
  polite offer ("Want me to also…?") is not a decision. Until it has answered,
  without a tool model, and with Settings → Chat → **Auto suggestions** off,
  the reply is something to read, as before.
- One that couldn't be read is tried again after 1, 5 and 30 minutes, then left.
- The ask's id is `prose:<key>@<when the reply came>`. The answer goes to the
  chat as the user's message, only the answer itself when there is one
  question; `dismiss` marks the reply read. Once the chat went on the answer
  is a 409.
- For the phones it is the same reply: the push that told of it stays, and no
  second one is sent.

Not in it: what is still running, a lead's threads and a swarm's members that
finish (their lead tells the user), chats answered in Telegram or Discord, and
routines that had nothing to say.

Muted chats and workspaces are in it. Muting stops the notifications only, and
the inbox is where the user finds what they would have said.

A row leaves when it was dealt with or its chat is gone, never because the
chat can't be seen for a moment:

- An agent's pane that drops out of Herdr's list stays as it last was while
  its computer isn't connected or Herdr can't be read, and else for 20 seconds
  (`hold` in `inbox.go`). One that was closed goes at once.
- A reply stays to be read while its agent works again: agents are woken by
  what they left running many times an hour. The next reply takes its place
  (`held_at`, `held_preview` in `attention_events`).
- Idle means looked at only for a pane that was seen working, blocked or done
  before. After a restart every chat is idle.

A question or an approval waits for a day (`userquestion.go`,
`electron/user-question.ts`), so one asked in the evening can be answered in
the morning.

The first time, the inbox takes what waits now, and what finished in the last
three days and was not read. Clients fold what has been unread for more than
a week under Earlier. Nothing to decide is ever folded away.

## HTTP API (Go, `inbox_routes.go`)

A chat is named as in [lead.md](lead.md): `alma:<threadId>`, `herdr:<pane>`;
a board card without one is `card:<id>`. A client leaves a `kind`, `source` or
`need` it doesn't know to its group: something to answer, or something to read.
Each computer has its own inbox; a client that shows several puts them
together. Times are Unix ms.

Computers whose hc's are connected list each other's terminals, so one Herdr
chat can be in the inbox of each. `open.mesh`, `<core>|<terminal>`, is the same
in all of them, and `core` in the answer is the computer's own. A client that
shows several has the chat once: when it can reach the computer the terminal
lives on, what that one says of it counts, a row or none; else the row of
another that lists it.

`daily: true` says that this computer has the daily reminder (below): a phone
shows the setting only for one that does.

```ts
type Item = {
  key: string;
  group: 'decide' | 'review' | 'read';
  source: 'alma' | 'bot' | 'herdr' | 'board';
  kind: 'question' | 'approval' | 'screen' | 'expired' | 'legion' | 'run' | 'reply' | 'failed' | 'card' | 'pr';
  title: string; project: string; agent: string;
  preview: string;                 // plain words, one line: the ask, or how the reply begins
  at: number;                      // since when it waits
  later?: number;                  // put off until then
  lead?: true;                     // it leads threads
  seen?: true;                     // looked at, nothing new since
  readAt?: number;                 // 'read': when it left
  back?: true;                     // 'read': it can be put back
  card?: { id: string; boardId: string; board: string; title: string };
  pr?: { number: number; url: string; title: string; need: 'fail' | 'conflict' | 'changes' | 'review' | 'merge' };
  asks: Ask[];
  open: { threadId?: string; pane?: string; tab?: string; workspace?: string; mesh?: string;
          boardId?: string; cardId?: string };  // the last two: a card with no chat of its own
};
type Ask = {
  id: string;
  ref: string;                     // the chat that asks: the item's, or a thread it leads
  from: string[];                  // the names on the way to that thread
  at: number;
  expired?: true;
  readOnly?: true;                 // can't be answered from here
  ask: LeadAsk | null;             // as in lead.md; null for a screen that could not be read
};
type Inbox = { rev: number; decide: number; review: number; later: number; items: Item[]; read: Item[]; core?: string; adopt?: true };
```

`read` is what was here in the last 7 days and is no more: one row for each
conversation, the last to leave first, 100 at most, counted nowhere. It has no
`asks`, and a chat that is in `items` again is not in it, nor is one that was
deleted or that a lead leads now. What was answered can be read again but not
put back, so it has no `back`.

| Request | Body | |
|---|---|---|
| `GET /api/inbox` | | `Inbox`: `decide` by what has waited longest, `review` by the newest |
| `GET /api/inbox/item?key=&ref=` | | `{key, ref, you, says, pr?}`: the user's last words, the whole reply after them, and the pull request |
| `POST /api/inbox/answer` | `{ref, ask, answers}` | One `{selected, text}` for each question, `selected` counting from 1 |
| `POST /api/inbox/dismiss` | `{ref, ask}` | Won't answer. A question is declined, and its turn goes on; a choice on a screen stays there, out of the inbox. An approval is allowed or denied, so it has none |
| `POST /api/inbox/later` | `{keys, until}` | Puts chats off, `null` brings them back. The same Later as in the chats' own lists. A new ask brings one back early |
| `POST /api/inbox/read` | `{keys, unread?, seen?, at?}` | Read, or kept as unread. An Alma chat's `readAt` moves with it. With `seen` it was only looked at: a pull request or a card stays. Without, the user is done with those too, until there is a new commit, another state, or the agent finishes the card again. A row of `read` with `back` is put back with `unread` |
| `POST /api/inbox/card` | `{id, do, text?}` | `do: "done"` accepts the card, `do: "send"` sends it back to its agent with `text` |
| `POST /api/inbox/adopt` | `{keys}` | Once: the unread chats a client kept for itself before there was an inbox |

Every `POST` answers with the whole `Inbox`. One that failed has `error`
beside it: 409 it moved on, 502 the terminal could not be looked at or the
answer could not be sent.

## Live

`/ws/threads` carries `{"type": "inbox_changed", "data": {rev, decide, review,
later}}` when the list changed. The counts are enough for the tab; a client
that shows the list fetches it again.

`/ws/inbox` carries that frame and nothing else, and says it once when a
client connects. It is for a phone that shows several computers' inboxes: of
all but one it has no `/ws/threads`. A computer without the route is too old
for the inbox (`GET /api/inbox` answers 404, or no JSON).

## Storage

Six tables in Alma's database (`store.go`): `attention_events` (what
finished, by chat), `attention_marks` (read, kept as unread, turned down),
`attention_asks` (questions and approvals as they were asked, so one is still
there after a restart), `attention_prose` (what a reply asks in its own words),
`attention_past` (what left, for `read`) and `attention_meta`.

## Desktop and Web

`desktop-native/internal/app/ibx_*.go`: the list (`ibx_list.go`), the reader
(`ibx_page.go`), the keys (`ibx_keys.go`), and where a click on an unread
message goes (`ibx_open.go`, the setting `general.unreadOpens`: `chat` or
`inbox`). In the inbox, reading never leaves it: only the right side changes.
It can be hidden in Settings, "Features to show" (`inbox`).

Every remembered computer that is connected has its inbox in the same list
(`ibx_far.go`), through the connection its chats already use. A row says which
computer it is on, and is read and answered there. One that drops out for a
moment changes nothing; after 15 seconds its rows say it is offline, and can
only be read.

## On the phones

iOS `ios-native/Alma/Inbox/`, Android `android-native/.../inbox/`: the first
tab, a list, and one card at a time. An answer or **Done** brings up the next
card. A swipe to the left puts a chat off, to the right is done with it.

On every client `read` is a folded group at the end of the list. It never opens
by itself, and a card of it brings up no other when it is put back.

- **Every paired computer** keeps its own inbox. The phone follows
  `/ws/inbox` of each and puts the lists together, a Herdr chat that several
  of them list once (`InboxMerge`, the same rule as on the desktop). What was
  last seen of a computer that is away stays in the list, and can only be read.
- **Done, Later and seen** go to every computer in reach that lists the chat,
  an answer only to the one its row is from. When that changes, with the card
  open, what was begun on the card stays.
- **The number** on the tab and on the app's icon is `decide`, added up over
  the computers.
- **A click on an unread message** (a notification, a row under Unread) opens
  the chat, or its card: the phone's own setting, as it is on the desktop.

### The silent push

A phone that is away hears of a change through its relay
(`internal/server/inbox_phones.go`, `internal/mobilepush/inbox.go`). Nothing
is shown and nothing rings. A phone asks for it in its push settings
(`inbox`: `count` or `wake`); one that turned notifications off gets none.

```json
{"kind": "inbox", "count": "2", "far": "core2:1", "gone": "alma:t1@1767190000000 herdr:w1:p2@1767190000000", "mac": "mac1"}
```

- `count`: how many wait for a decision on that computer. A phone paired with
  this computer alone asks for `count`, and iOS sets it as the icon's number
  (`aps.badge`) without starting the app; one with several asks for `wake`
  and adds them up itself.
- `far`: how many of those live on which other computer, by its `core`. That
  one tells of them too, so a phone paired with both leaves them out here.
- `gone`: chats that left the inbox, and when. Their notifications leave the
  phone, except those that came later. At most 40.

Android gets the push only when `gone` has something in it: its icon has no
number of its own to set.

## The daily reminder

Off by default. `general.inboxReminder` is a time of the computer's clock,
`"HH:MM"`, or empty, set in Settings, General, or on a phone. Once a day, at
that time, the computer says how many wait for a decision and how many to be
read, without the replies the lists fold away as old
(`internal/server/inbox_daily.go`). It says nothing when nothing waits, or
while the inbox is hidden. A computer that was asleep says it when it wakes, if
the day isn't over; a time set after it has passed counts from tomorrow.

- The desktop app gets `inbox_reminder` (`{decide, review}`) on `/ws/threads`,
  adds the inboxes of the computers it is connected to, and shows one
  notification that stays until it is clicked or the inbox is opened
  (`ibx_daily.go`).
- The phones get a push of the kind `reminder` when nobody is at the computer.
  It is of no chat: a tap opens the list. It isn't held back for a summary, and
  a phone that turned notifications off gets none.

## From the command line

`alma inbox` lists it and `alma inbox show <key>` prints one in full, both with
`--json`. The bundled `inbox` skill tells agents when to use them. They only
read, and there is no command that answers: what is asked in the inbox is the
user's to decide, and an agent that could answer would decide for them.
