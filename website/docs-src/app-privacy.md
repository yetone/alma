---
description: What the Alma app for iPhone and iPad handles, where it goes, and what is never collected.
---

# Alma App Privacy Policy

Effective January 1, 2027. This policy covers **Alma for iPhone and iPad**, listed on the App Store as Alma Agent. The browser extension has [its own policy](/privacy).

The short version: the app is a window onto Alma on your own computer. Your chats and agents live on that computer, and the connection to it is end-to-end encrypted. The app has no ads, no analytics and no tracking, and we don't sell or share your data.

## How it works

You pair the app with Alma on a computer of yours. From then on it shows what that computer has: chats, coding agents, boards, files and the screen, when you open it. What you type, pick or say goes to that computer, and Alma there does the work.

You don't need an account to use the app. **Try the demo** on the first page needs no computer either: everything in it is made up, stays on your device and is gone when you leave it.

## Permissions

iOS asks before each of these, the first time you use it. The app works without them, except for the part that needs one, and you can change your mind in **iOS Settings → Apps → Alma**.

| Permission | What it is for |
| --- | --- |
| Camera | To scan the pairing code on your computer, and to take a photo when you choose **Take Photo** for a message. The pairing code is read on the device; no picture of it is kept. |
| Photos | To send the pictures and videos you pick, and to save a picture from a chat when you ask. The app sees only what you pick. |
| Microphone | To dictate text and to record voice messages, only while you are doing so. |
| Speech recognition | To turn what you dictate into text. |
| Local network | To connect straight to your computer when both are on the same network. |
| Notifications | To tell you that a reply is ready or that an agent needs an answer. |

## Where your data goes

1. **To your computer.** Chats, pictures, voice messages and everything else you send go to Alma on the computer you paired. They stay there until you delete them.
2. **Through the relay, encrypted.** On the same network the app talks to your computer directly. Elsewhere the traffic passes through a relay, `relay.alma.now` or one you run yourself. It is end-to-end encrypted by default with keys made from the pairing code, so the relay passes on data it can't read, and it keeps none of it.
3. **To the AI services you chose.** Alma on your computer sends your messages to the AI providers and agents you set up there. Their privacy policies apply to what they receive.
4. **To Apple, for notifications.** A notification carries a title and the first words of a reply or question. The relay and Apple's push service deliver it, and this short text isn't end-to-end encrypted. Your computer keeps your device's push token to send it. Turn notifications off in iOS Settings to stop this.

The live picture of a screen or a browser goes from your computer to the app directly where possible, and otherwise through Cloudflare's servers, encrypted either way.

## Dictation

By default the app uses Apple's speech recognition. It runs on the device where iOS supports that; otherwise Apple may process the recording under [its privacy policy](https://www.apple.com/legal/privacy/). In **Settings → Voice input** you can choose a model that runs only on your device (downloaded once from Hugging Face or its mirror), your own computer, or Doubao with your own key, which sends the recording to Volcengine.

## Other connections

The app contacts these only for what is described here:

- **Site icons.** To draw the small icon beside a link in a reply, the app asks Google's icon service, or the site itself, for that site's name. Neither the full link nor your chat is sent.
- **Web content in a chat.** Pictures on the web that a reply shows, and web pages or cards you open, load from their own sites.
- **Shared web pages.** When you choose to share a card as a web page, its content is uploaded to `share.alma.now`, or to a server you set, and anyone with the link can open it. On `share.alma.now` it is kept under the Alma account your computer is signed in with. Stop sharing it in **Settings → Shared web pages**.
- **Firewood.** This optional small game is a page on its author's site, `screen.toys`, and loads when you open it.
- **Christmas music.** At Christmas the app can download one tune from our server, `assets.alma.now`.

As with any connection, the servers above see your IP address. Cloudflare, which hosts the relay and our pages, may keep technical logs such as times, IP addresses and requested addresses for a few days, to keep the service running and stop abuse. We don't use them to find out who you are.

## What we don't do

- No advertising, and no advertising identifier.
- No tracking across apps or websites, by us or by anyone else.
- No analytics or usage statistics from this app.
- No selling of data, and no training of models on it.

Alma on your computer can send anonymous usage statistics, never chats or files. Turn them off there in **Settings → Privacy**.

## What is kept, and deleting it

On your device the app keeps the pairing keys in the iOS Keychain, your settings, and copies of recent chats and pictures so that they open quickly.

- **Forget a computer** in the app's Settings to remove its pairing. To shut out every paired device, make a new pairing code on the computer.
- **Delete a chat** and it is deleted on the computer too.
- **Delete the app** to delete its settings and copies.
- To have anything else removed, such as a shared page you can no longer reach, ask us at the addresses below.

You can withdraw any permission in iOS Settings at any time.

## Children

The app isn't made for children under 13, and we don't knowingly collect data from them.

## Changes and questions

If this policy changes, the new version appears on this page with a new date. Ask questions on [GitHub](https://github.com/yetone/alma/issues) or [Discord](https://discord.gg/h5brCvjVDM).
