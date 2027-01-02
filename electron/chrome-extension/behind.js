// The browser stays the user's while agents work in it. A page an agent
// works in opens tabs and windows of its own (a link for a new tab, a
// script's window.open, a sign-in window), and Chrome shows each at once, in
// front of what the user looks at: here they go behind, into the agent's tab
// group, and the user gets their tab and their window back. And an agent's
// tab makes no sound until the user looks at it.

import { known, state } from "./cdp.js";

// what the user has up: the tab shown in each window, and the window in
// front (-1 while another app is, undefined until Chrome says). On a Mac
// Chrome sends nothing when another app comes in front, and once a page asks
// for a window it is too late to ask: seeFront runs around each action.
const shown = new Map();
let front;

// a tab whose page opened it → the tab of that page
const from = new Map();

// windows that pages asked for and that haven't come yet
const asked = [];
// a tab comes this soon after its page asked for it; without a click to
// speak for it Chrome mostly blocks it, so that one isn't waited for long
const COMES_MS = 1500;
const UNASKED_MS = 300;

// tabs ("t12") and windows ("w3") that come to the front by themselves, and
// what is there again after them
const itself = new Map();
const SETTLES_MS = 2000;
// until when a window of Chrome's in front of another app is a page's doing
let over = 0;

let group = async () => false;
let took = () => {};
// onOpened takes what puts a tab in a session's tab group: (session, tab,
// window) → whether it is there now
export function onOpened(fn) { group = fn; }
// onTook hears when a page brought Chrome in front of the app the user is
// in, which no extension can undo
export function onTook(fn) { took = fn; }

chrome.tabs.query({ active: true }).then((all) => {
  for (const t of all) if (!shown.has(t.windowId)) shown.set(t.windowId, t.id);
}).catch(() => {});
export async function seeFront() {
  const w = await chrome.windows.getLastFocused().catch(() => null);
  // not a window that came up meanwhile
  if (w && (front === undefined || shown.has(w.id))) front = w.focused ? w.id : -1;
}
seeFront();

const looked = (tabId) => [...shown.values()].includes(tabId);

// working is whether what a page does is an agent's doing: not once the
// user looks at the tab with no action going on in it, or drives it from
// their phone
const working = (t) => !!t && !!t.by && !t.kept && (t.acting > 0 || !looked(t.tabId));

function mark(key, back) {
  const m = { back };
  itself.set(key, m);
  setTimeout(() => { if (itself.get(key) === m) itself.delete(key); }, SETTLES_MS);
}

function marked(key) {
  const m = itself.get(key);
  itself.delete(key);
  return m;
}

const show = (tabId) => chrome.tabs.update(tabId, { active: true }).catch(() => {});
const raise = (windowId) => chrome.windows.update(windowId, { focused: true }).catch(() => {});

chrome.tabs.onActivated.addListener(({ tabId, windowId }) => {
  const m = marked("t" + tabId);
  if (m) return void (m.back !== undefined && show(m.back));
  shown.set(windowId, tabId);
  unhush(tabId);
});

chrome.windows.onFocusChanged.addListener((id) => {
  const m = marked("w" + id);
  if (m) return void raise(m.back);
  if (id !== -1 && front === -1 && Date.now() < over) {
    over = 0;
    took();
  }
  front = id;
  if (id !== -1) unhush(shown.get(id));
});

chrome.windows.onRemoved.addListener((id) => { shown.delete(id); });

// Chrome says a page asks for a window some milliseconds before the tab is
// there. The tab itself names the user's tab as its opener when it comes up
// beside it, so this is what tells whose it is.
chrome.debugger.onEvent.addListener((src, method, p) => {
  if (method !== "Page.windowOpen" || !working(known(src.tabId))) return;
  asked.push({ tabId: src.tabId, url: p.url, until: Date.now() + (p.userGesture ? COMES_MS : UNASKED_MS) });
});

// opener is the agent's tab whose page opened this one, if one did
function opener(tab) {
  const now = Date.now();
  for (let i = asked.length; i--;) if (asked[i].until < now) asked.splice(i, 1);
  const user = shown.get(tab.windowId);
  const fits = asked.filter((a) => (!tab.pendingUrl || tab.pendingUrl === a.url) &&
    (tab.openerTabId === undefined || tab.openerTabId === a.tabId || tab.openerTabId === user));
  const a = fits.find((x) => x.tabId === tab.openerTabId) || fits[0];
  if (a) {
    asked.splice(asked.indexOf(a), 1);
    return known(a.tabId);
  }
  const t = known(tab.openerTabId);
  return working(t) ? t : undefined;
}

chrome.tabs.onCreated.addListener((tab) => {
  const t = opener(tab);
  if (!t) return;
  from.set(tab.id, t.tabId);
  state(tab.id).by = t.by;
  t.opened.push({ id: tab.id, put: aside(t, tab) });
});

// aside puts a tab an agent's page opened behind, and the user's own back in
// front. In a tab the user is looking at it comes up as it would for them.
async function aside(t, tab) {
  const beside = shown.has(tab.windowId);
  const user = shown.get(tab.windowId);
  const watched = beside ? user === t.tabId : shown.get(front) === t.tabId;
  if (front === -1) {
    if (!beside) over = Date.now() + SETTLES_MS;
  } else if (front !== undefined && front !== tab.windowId && (beside || !watched)) {
    mark("w" + tab.windowId, front);
    raise(front);
  }
  if (!watched) {
    if (!beside) mark("t" + tab.id);
    else if (tab.active) {
      mark("t" + tab.id, user);
      show(user);
    }
    chrome.tabs.update(tab.id, { muted: true }).catch(() => {});
  } else if (!beside) return; // a window of its own, as its page wants it
  // a window of its own is folded into the one its page is in: the two pages
  // still reach each other there
  const src = beside ? null : await chrome.tabs.get(t.tabId).catch(() => null);
  const windowId = src ? src.windowId : tab.windowId;
  if (!(await group(t.by, tab.id, windowId)) && src) await chrome.tabs.move(tab.id, { windowId, index: -1 }).catch(() => {});
}

// hush mutes an agent's tab the user isn't looking at. One they let play, or
// muted or unmuted themselves, is left so.
export async function hush(tabId) {
  const tab = await chrome.tabs.get(tabId).catch(() => null);
  const m = tab && tab.mutedInfo;
  if (!m || m.muted || m.reason === "user" || tab.active || tab.audible) return;
  await chrome.tabs.update(tabId, { muted: true }).catch(() => {});
}

// unhush gives a tab the user looks at its sound back
async function unhush(tabId) {
  if (tabId === undefined) return;
  const tab = await chrome.tabs.get(tabId).catch(() => null);
  const m = tab && tab.mutedInfo;
  if (m && m.muted && m.extensionId === chrome.runtime.id) await chrome.tabs.update(tabId, { muted: false }).catch(() => {});
}

// pageOpened is whether an agent's page opened this tab
export const pageOpened = (tabId) => from.has(tabId);

// gone forgets a closed tab, and is the tab whose page had opened it: where
// its agent goes on, as after a sign-in window
export function gone(tabId) {
  const src = from.get(tabId);
  from.delete(tabId);
  for (const [k, v] of from) {
    if (v !== tabId) continue;
    if (src === undefined) from.delete(k);
    else from.set(k, src);
  }
  const t = known(src);
  const i = t ? t.opened.findIndex((o) => o.id === tabId) : -1;
  if (i >= 0) t.opened.splice(i, 1);
  return src;
}
