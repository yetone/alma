---
description: Let Alma work in your own browser, with your sign-ins, in a tab group of its own that never touches the tabs you are using.
---

# Browser Extension

With Alma's browser extension, a chat can use the browser you already use, where you are already signed in: read your GitHub notifications, fill in a form, collect prices from ten pages.

## It keeps to its own tabs

Every chat works in **a tab group of its own**, called Alma, opened behind the tab you are on.

- Alma doesn't switch your tab or type into a page you have open. One of its own tabs comes to the front only if you ask to see it.
- Tabs and windows its pages open, such as a sign-in window, go into the group too, behind your tab.
- Its tabs make no sound until you look at them.
- Point it at one of your tabs and it opens that address again in its own group. Yours stays as it was.
- Several chats can use the browser at once, each in its own group (Alma, Alma 2, …).

You can watch: click any tab in the group. Close the group whenever you like.

## Add the extension

Get [**Alma Browser** from the Chrome Web Store](https://chromewebstore.google.com/detail/alma-browser/meaojblmncdbfbkgfefiimiekddebmhd) and press **Add to Chrome**. It finds Alma on your computer by itself; there is nothing to fill in.

It works with Google Chrome, Microsoft Edge, Brave, Vivaldi and other browsers built on Chromium. In Edge, press **Get**, and **Allow** if Edge asks about extensions from other stores.

You don't have to do this beforehand. When a chat needs your browser and the extension isn't there, **a short guide appears in the chat**, with a button that opens the store page in the browser you pick. Alma sees the extension connect, and the chat can go on.

On iPhone, iPad and Android the guide appears in the chat too, and its button opens the page on your computer. To add the extension there, sit down at the computer or tap **Control the computer from here**.

The same guide is in **Settings → Browser Extension**. After this once, the extension connects whenever the browser and Alma are both running.

### If the store doesn't open

Alma keeps a copy of the extension that you can add without the store. Press **Add by Hand** in the guide, then:

1. **Open the extensions page.** One button does it. On Windows and Linux it also copies the address for you to paste.
2. **Turn on Developer mode**, at the top right of that page.
3. **Drag the folder** from Alma onto that page.

The browser updates the extension from the store. The one added by hand updates together with Alma. Keep only one of the two.

::: tip
The extension must be on the computer Alma runs on. If your app is connected to Alma on another computer, open Alma there and add it.
:::

## Use it

Ask in your own words:

```
Check my GitHub notifications and tell me which need an answer
Find the invoice for November in my Gmail
Fill in this form with my company's details, but don't send it
```

For pages that need no sign-in, Alma uses its built-in browser and leaves yours alone. Say "use my browser" to choose yours.

While Alma works in your browser, every tab shows a bar saying that Alma is debugging it. That is how the browser reports an extension that clicks and types, and no extension can hide it. It goes away within about ten seconds of the end of Alma's turn. [You can turn it off yourself](#the-debugging-bar).

## From the command line

Skills and scripts use the same extension through `alma browser`:

```bash
alma browser status                 # is the extension connected?
alma browser open https://github.com/notifications
alma browser snapshot --interactive # the page, each control with a ref such as e12
alma browser click e12
alma browser type e14 "hello" --enter
alma browser screenshot
```

A `ref` belongs to the snapshot it came from. After the page changes, take a new snapshot. `alma browser help` lists every command.

## Your data

The extension talks only to Alma on the same computer. What it reads and where that goes is in its [privacy policy](/privacy).

## If something is off

**The chat says to open your browser.** The extension is installed and the browser is closed. Open it and the chat goes on.

**The extension says "Not connected to Alma".** Check that Alma is running on this computer. It connects by itself within a few seconds.

**The extension says "Alma is using another browser".** Alma works in one browser at a time. Press **Use this browser** to move it here.

**"Reload the extension once."** The browser still runs an old version. Press the reload button on Alma's card on the extensions page. Later versions update by themselves.

**The extension disappeared or won't load.** Add it again from **Settings → Browser Extension**. If you added it by hand, don't move or delete the folder it came from; the browser reads it at every start.

**You pressed Regenerate under Auth Token.** There is nothing to do: the extension gets the new token from Alma by itself.

## The debugging bar

Only a flag at the browser's start keeps the bar away. Quit Chrome completely, then start it like this:

```bash
# macOS
open -a "Google Chrome" --args --silent-debugger-extension-api
```

On Windows, add ` --silent-debugger-extension-api` to the end of **Target** in the properties of the shortcut you start Chrome with.

The browser then shows the bar for no extension at all, so do this only if you trust the ones you have. It lasts until you quit the browser and start it without the flag.
