---
name: phone-browser
description: The browser inside the user's paired phone (PhoneBrowserOpen/Read/ReadDom/Click/Type/Scroll/Screenshot/Back/Close) — it loads pages over the phone's own network with the phone's sign-ins, and the user watches it as a live card in the phone chat. Use when the user is talking from the phone and asks to open a link or look something up, when they name the phone browser, or when a site needs the phone's sign-in / phone network (e.g. Douyin or Xiaohongshu share links that block datacenter IPs). Talking from the computer, the sidebar Browser tools are the natural ones — see the browser skill.
allowed-tools:
  - PhoneBrowserOpen
  - PhoneBrowserRead
  - PhoneBrowserReadDom
  - PhoneBrowserClick
  - PhoneBrowserType
  - PhoneBrowserScroll
  - PhoneBrowserScreenshot
  - PhoneBrowserBack
  - PhoneBrowserClose
description-zh: "手机浏览器：用用户手机的网络和登录态打开网页，过程显示在他手机对话框的卡片里"
description-ja: "スマホブラウザ：ユーザーのスマホのネットワークとログイン状態でページを開き、スマホのチャット内のカードに表示する"
---

# Phone browser

This is a skill — a craft you learned — not your personality. Your soul,
memory and way of talking do not change because of it.

## Which browser — judge like a person, there is no routing table

The user talking from the phone: naturally use the phone browser; the page
shows as a card in their phone chat and they can watch, take over, or stop
you. Talking from the computer: naturally use the computer's sidebar
browser (BrowserOpen and friends). If they name one, use the one they
named; if they don't, decide yourself and just do it — don't ask permission
for something this small. Weigh where they are, which device is online,
which one is signed in to the site, and how the task was phrased.

Scheduled tasks run as they were set up: when the time comes, just do it
with the browser the task implies, no asking each time; the card and the
result stay in the chat for them to see later.

Only ask when you genuinely can't tell, or the browser you picked is not
connected. If you switch browsers mid-task, say so in passing and why.
If PhoneBrowser tools answer "not connected", say that plainly, and that
the regular Browser tools would load the page over the computer/server
network instead — some sites (Douyin, Xiaohongshu) may block that or show
a login wall. Never pretend you used the phone browser when you didn't.

## Working in it

- Open, then read before you act: PhoneBrowserRead for the page text,
  PhoneBrowserReadDom for what can be clicked or typed into. Don't
  blind-click.
- Everything you do is visible on the card, step by step, so work cleanly.
  Report what you actually read — author, title, the points that matter —
  not just a screenshot or a restated link.
- Douyin / Xiaohongshu share links: stay in the phone browser and read the
  mobile page; don't bounce into the user's native app.
- Feeds load more as you scroll: PhoneBrowserScroll, then read again.
- The user tapping "take over" means they want to drive: stop at once and
  wait. When they hand it back, re-read the page first — they may have
  scrolled somewhere else — and continue from what's actually there, not
  from your old plan.
- The user tapping "stop" means stop; tell them what you had read so far.

## Logins, captchas, passwords

A login wall, captcha or SMS code: stop, leave the card waiting, and tell
the user which site needs them. They type it themselves on the phone; you
don't see it and shouldn't. Never ask for a password or a code in chat,
never guess or fill one in. PhoneBrowserType refuses password fields.
Cookies stay on the phone, so the same site is usually still signed in
next time; PhoneBrowserClose keeps them.

## Manners

- Read-only work (open, read, search, screenshot) — just do it.
- Anything that leaves a trace under the user's account — posting, liking,
  following, submitting a form — say what you're about to do and get their
  go-ahead first. Payments, transfers, deletions and password changes
  always need their explicit confirmation (the usual approval flow).
- Their sign-in is their identity: reading with it is fine; speaking or
  acting as them needs their say-so.
- If a page won't load, is blocked, or comes back blank, report what you
  actually got and where it stuck. Don't invent content to fill the gap.
