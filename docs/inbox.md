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
| `review` leaves when it is read | A reply asks for nothing else. |
| The number on the tab is `decide` alone; `review` alone is a dot | A number that counts everything is soon looked at by nobody. |
| What the user sees is looked at again before an answer is sent | The agent may have been answered elsewhere, or ask something else by now: 409, with the list as it is. |
| Worked out when something changes, never on a timer | An idle Alma stays idle. |

## What is in it

| Group | `kind` | What |
|---|---|---|
| `decide` | `question` | A question an Alma chat, a bot or a coding agent asked with choices |
| | `approval` | A tool that waits to be allowed |
| | `screen` | An agent in herdr that is blocked on a choice in its terminal |
| | `expired` | A question whose turn is over. The answer goes to that chat as a new message. An approval that ran out can only be looked at |
| `review` | `reply` | A reply, or an agent's round, that finished and was not read |
| | `failed` | A turn that ended in an error |

Not in it: what is still running, muted chats, a lead's threads and a swarm's
members that finish (their lead tells the user), chats answered in Telegram
or Discord, and routines that had nothing to say.

A question or an approval waits for a day (`userquestion.go`,
`electron/user-question.ts`), so one asked in the evening can be answered in
the morning.

The first time, the inbox takes what waits now, and what finished in the last
three days and was not read. Clients fold what has been unread for more than
a week under Earlier. Nothing to decide is ever folded away.

## HTTP API (Go, `inbox_routes.go`)

A chat is named as in [lead.md](lead.md): `alma:<threadId>`, `herdr:<pane>`.
Each computer has its own inbox; a client that shows several puts them
together. Times are Unix ms.

```ts
type Item = {
  key: string;
  group: 'decide' | 'review';
  source: 'alma' | 'bot' | 'herdr';
  kind: 'question' | 'approval' | 'screen' | 'expired' | 'reply' | 'failed';
  title: string; project: string; agent: string;
  preview: string;                 // the ask, or how the reply begins
  at: number;                      // since when it waits
  later?: number;                  // put off until then
  lead?: true;                     // it leads threads
  asks: Ask[];
  open: { threadId?: string; pane?: string; tab?: string; workspace?: string };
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
type Inbox = { rev: number; decide: number; review: number; later: number; items: Item[]; adopt?: true };
```

| Request | Body | |
|---|---|---|
| `GET /api/inbox` | | `Inbox`: `decide` by what has waited longest, `review` by the newest |
| `GET /api/inbox/item?key=&ref=` | | `{key, ref, you, says, pr?}`: the user's last words, the whole reply after them, and the pull request |
| `POST /api/inbox/answer` | `{ref, ask, answers}` | One `{selected, text}` for each question, `selected` counting from 1 |
| `POST /api/inbox/dismiss` | `{ref, ask}` | Won't answer. A question is declined, and its turn goes on; a choice on a screen stays there, out of the inbox. An approval is allowed or denied, so it has none |
| `POST /api/inbox/later` | `{keys, until}` | Puts chats off, `null` brings them back. The same Later as in the chats' own lists. A new ask brings one back early |
| `POST /api/inbox/read` | `{keys, unread?, at?}` | Read, or kept as unread. An Alma chat's `readAt` moves with it |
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

Four tables in Alma's database (`store.go`): `attention_events` (what
finished, by chat), `attention_marks` (read, kept as unread, turned down),
`attention_asks` (questions and approvals as they were asked, so one is still
there after a restart) and `attention_meta`.

## Desktop and Web

`desktop-native/internal/app/ibx_*.go`: the list (`ibx_list.go`), the reader
(`ibx_page.go`), the keys (`ibx_keys.go`), and where a click on an unread
message goes (`ibx_open.go`, the setting `general.unreadOpens`: `chat` or
`inbox`). In the inbox, reading never leaves it: only the right side changes.
It can be hidden in Settings, "Features to show" (`inbox`).
