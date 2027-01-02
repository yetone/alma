# 880: The new chat was the first to go

2027-01-02 · found in the "stuck chat" events (5,086 in 14 days, about 1,040
people) · desktop, all platforms

## What happened

- With a dozen chats opened since the launch, a project's **+**, New chat in
  group, a category's + and a chat dropped into a split showed an empty,
  loading pane for about four seconds. Then the chat appeared.
- 96 % of the stuck-chat events of the last week came within eight seconds of
  the chat being made. Four of five people who had one had it this way.

## Cause

- The app keeps the live state of the 12 chats used last (`maxLiveThreads`).
  `state(id)` makes a missing one and then lets go of the longest unused.
- The eviction ran before the new state had a time of use, so its time was 0:
  the longest unused of all. Only the chat on screen was spared, and a chat
  being made is not on screen until its maker says so.
- The caller kept writing into a state that was no longer in the map. The
  window opened the chat, found nothing for it, and waited for the watchdog,
  which reads a silent chat again after four seconds.
- Nobody saw it while testing: it takes 13 chats, and a fresh run has one.

## Fix

- The state is stamped before the eviction, and the eviction never takes the
  one it was called for (`evictStates(keep)`).

## Checks

- `new_chat_state_test.go`: with 13 chats open, the state asked for is the one
  kept and the longest unused one goes; a project's + shows its chat at once;
  the first message of a new chat stays on screen. The first two fail on the
  code before this change.

## Lesson

A cache that evicts on insert must not count the new entry among the
candidates. And a watchdog that heals a fault in four seconds hides it: the
people who meet it see a slow app, and only the event says why. Read those
events, grouped by what the person had just done.
