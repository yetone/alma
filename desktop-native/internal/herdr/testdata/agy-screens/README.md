Antigravity CLI (agy) screens as a herdr pane's text (`pane.read`, source
visible), captured from agy 1.5.25 in tmux on 2026-12-08. The banner on top is
left out, and rules wider than 80 columns are cut to 80.

- `idle-list`: agy idle, its last answer ending in a numbered list, the input
  box under it. herdr calls this pane blocked; it asks nothing.
- `approval`: agy's "Run this command?" with four numbered choices, the cursor
  on the first, and keys under them. The input box is gone.
- `question`: agy's ask_question ("Question 1/1: …"), choices and keys.
- `report-2026-12-08-idle-list`: modelled on the 2026-12-08 report (X:
  @Orz_C): idle after "Conversation compacted", the answer ending in "1. 已更新
  … 2. 已通过 hc send …" with sub-bullets, in a 60-column pane. The phone showed
  the two items as choices to pick.
- `multi-question`: agy 1.5.26's ask_question with two questions, the first a
  multiple choice ("Question 1/2", `[ ]` boxes, "space Toggle · enter
  Submit"). Enter on a box there answers the question with nothing ticked
  (Discord: BigXiaXia, 2026-12-10).
- `subagent-approval`: agy 1.5.27, a subagent's Bash call waiting in the
  "┃ self needs approval for Bash … ctrl+k approve · alt+j manage" panel over
  the input box, the subagents' list under it (X: @_Orion0o, 2026-12-10:
  herdr-core refused messages with "is blocked (permission)" while the chat
  showed the turn finished).
- `file-permission`: agy 1.5.27's "Allow creation of this file?" for a file
  outside the workspace, three numbered choices, the input box gone.
- `question-wrapped`: agy 1.5.30's ask_question in a 100-column pane, four
  choices with a sentence each. agy wraps each back to the first column
  (X: @blankrezzz, 2026-12-13: only the first row was read).
- `question-cjk`: the same in Chinese in an 80-column pane. A choice that
  doesn't fit beside its number goes all on the rows under it ("  2." alone),
  and the list read as one without numbers, the keys line a sixth choice.
- `startup-shell`, `startup-box`, `startup-ready`: agy 1.5.30 started from a
  shell, read every 0.5s (2026-12-14, Discord: Cerk). First the shell's line
  with `agy` typed, then agy's box and "? for shortcuts" about a second in,
  then the same box redrawn with the plan, the model and the Auto mode
  placeholder. A message pasted before the box was there was dropped.
- `quota-limit`: agy 1.6's "Quota limit reached" dialog after a message
  (2026-12-18): three choices without numbers, each with a dim line under it
  that says what it does, level with the choices, and "Keyboard: … esc
  Close" under them. The transcript ends in the person's message, and hc
  calls the pane done; the lines under the choices read as choices too. The
  link's parameters past `utm_source` are left out.
- `trust-folder`: agy 1.6.1 started in a folder new to it, in a 120-column
  pane: "Accessing workspace:" over the folder (here a made-up path), "Do
  you trust the contents of this project?", two choices without numbers and
  "↑/↓ Navigate · enter Confirm"; the status line at the bottom, no input
  box. herdr-core refused the first message with "t30 is blocked
  (permission)" (Discord: HuanCheng Bai, 2026-12-21).
- `report-2026-12-23-skills-panel`: modelled on the 2026-12-23 report's
  screenshot (X: @_Orion0o), not captured: agy's `/skills` panel under the
  input box, no footer. The transcript has nothing of it, and the chat
  showed nothing at all.
- `idle-artifact`: modelled on the 0.4.3188 report (GitHub: #1230), not
  captured: agy 1.6.5 idle after an answer ending in a list of what is left,
  with "1 artifact · /artifact to review" for a footer in the place of "? for
  shortcuts" (the words are agy 1.6.7's own, `%d %s · /artifact to review`).
  The chat stayed "waiting on you".
