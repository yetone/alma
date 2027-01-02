# 894: Select Text had no Copy for what was selected

2027-01-02 · reported by @heyiwei5 on X and in GitHub #1294 · iOS, Android

## What happened

On the phones a hold on a message opens its menu, and Select Text shows the
message as text to pick from. With a passage selected, the bar under the text
offered Quote and Ask in Side Chat, and the top bar Copy All. Nothing on the
page copied the passage. People took the whole message and cut it down by
hand, or read it as "text in the chat cannot be selected and copied".

## Cause

The system's Copy was still there, in the small menu over the selection, but
Quote and Ask in Side Chat were put in front of it (`own + suggestedActions`
on iOS, menu order 0 and 1 on Android). With the two of them first, Copy fell
behind the menu's arrow or "⋮". Each of the two was added as the first thing
to do with a passage, and neither time was the menu looked at as a whole.

On Android the two file actions and Quote were also added to that menu as
plain English words, past the translation every other word goes through.

## Fix

- The bar under the text has Copy first once something is selected, in every
  place the sheet opens: chats, bot chats, agents, and the agent's terminal
  text, which has no Quote and had no bar at all. It copies letter for letter
  (a line of code keeps its indent) and closes the sheet, as Copy All does.
- In the menu over a selection the system's Copy comes first, then our own,
  then the rest of the system's (`UIMenu.overSelection`, `AFTER_COPY`). The
  same for picking a passage of a file in an agent's folder.
- On iOS the three actions are a row of our own under the text. In the
  system's bottom bar the third one went behind a "…", on a wide iPhone too.
  Where three don't fit, the icons go first.
- The menu's words are translated on Android.

## Checks

`SelectionCopyTests` and `SelectTextCopyUITests` (iOS), `SelectionCopyTest`
and `SelectTextCopyTest` (Android).

## Lesson

An action of our own never goes in front of the system's Copy. When a menu or
a bar gains an action, look at the whole of it on the narrowest phone, and ask
whether the most common action is still the first one seen.
