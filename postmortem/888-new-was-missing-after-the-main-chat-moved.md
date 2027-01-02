# 888: `/new` was missing in a conversation just made Alma's main one

2027-01-02 · GitHub: sudoviber (yetone/alma#1768) · server, seen on the desktop

## What happened

`PUT /api/personal/main` (also `alma personal main`, and New chat on Alma's
card) made another conversation her main one. The desktop showed it as hers,
but `/new` was not among its commands until the app was started again.

## Cause

There are two records of the same fact. The personal agent keeps the main
conversation in its settings; Alma's bot keeps it as its own chat
(`dm_thread_id`). The route changed only the first. The second was brought
in line by the next `GET /api/bots`, as a side effect of reading.

The clients offer `/new` by the bot's chat they have in hand. They read the
bots again when they hear `bot_state_changed`, and nobody sent it: the
switch announced only `personal_state_changed`. `/new` itself does not have
the fault, because it writes both and the write is announced.

## Fix

`personal.Service.OnMainSet` is called by the route once the switch is done.
The server moves Alma's bot to the same conversation there
(`mainSetForBots`) through `Registry.UpdateBot`, which announces it. Desktop
and phones already listen, so no client changed.

## Checks

`TestChoosingTheMainChatMovesAlmasBot`: after the switch the bot has the new
conversation and the clients were told; a conversation that doesn't exist
changes and announces nothing. It fails without the wiring.

Not checked: the menu itself in a running app.

## Lesson

A fact kept in two places has to be written in both by whoever changes it.
Putting it right on the next read hides the gap from everyone who reads
again, and leaves it with everyone who was told there is nothing to read.
