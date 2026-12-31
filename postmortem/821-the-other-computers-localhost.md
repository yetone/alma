# 821: A link to the other computer's localhost opened ours

2026-12-31 · X (@Hikamous_desu) · desktop, conversations on another computer

## What happened

An agent on another computer started a dev server and answered with its
address, `http://localhost:3000`. A click on it in the conversation opened
that address in the browser of the computer in front of the user, where
nothing listens on the port, or something else does. The same address in the
agent's terminal opened the right page.

## Cause

`localhost` was carried to the other computer in three places only: the
terminal's links, the dock's browser and the menu item that opens a link in
that computer's own browser. A click in a reply, a code span or a command's
output, and the menu's "Open in System Browser", went to the system browser
with the address as written. An Alma chat on another computer had the same
gap.

## Fix

`link_loopback.go`: a loopback address clicked in a conversation on another
computer becomes the address of a port of ours that is carried to it
(`rcLoopbackURL`, which the terminal already used). `0.0.0.0`, as servers
print it, counts as that computer's loopback. Every place that opens a link
of a conversation asks for the conversation's computer. Copy Link keeps the
address as written, and links to anywhere else are untouched.

## Checks

`TestLoopbackLinkGoesThroughItsComputer`: reply, command output, menu and an
Alma chat, with something else answering on the same port here; and the same
links in a conversation on this computer stay as they are.

## Not covered

A pane on a further machine of the other computer (`hc machine`): its
localhost is neither computer's, and its links still open as written.

## Lesson

A link's meaning depends on where it was written. When a view can show
another computer's content, "open" needs the computer, not only the address.
