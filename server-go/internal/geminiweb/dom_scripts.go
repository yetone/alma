package geminiweb

import (
	"encoding/json"
	"fmt"
)

// The scripts below are pure browser-side JS (no Playwright). They run inside
// the gemini.google.com tab via BrowserDriver.Eval (Chrome DevTools
// Runtime.evaluate through ChromeRelay, or Magpie browser's evaluate action).
// Each returns JSON.stringify(...) so the caller always parses a clean string.

const domHelpersJS = `
const INPUT_SELECTORS = [
  'rich-textarea [contenteditable="true"]',
  'div.ql-editor[contenteditable="true"]',
  '[role="textbox"][contenteditable="true"]',
];
const SEND_BUTTON_SELECTORS = [
  'button.send-button',
  'button[aria-label*="Send" i]',
  'button[aria-label*="发送"]',
  'button[aria-label*="傳送"]',
  'button[data-test-id*="send" i]',
  'button[mattooltip*="Send" i]',
  'button[mattooltip*="发送"]',
];
const STOP_SELECTORS = [
  'button.send-button.stop',
  'button[aria-label*="Stop response" i]',
  'button[aria-label*="Stop" i]',
  'button[aria-label*="停止"]',
  'button[aria-label*="中止"]',
  'button[mattooltip*="Stop" i]',
  '[data-test-id*="stop" i]',
];
const MODEL_SWITCHER_SELECTORS = [
  '[data-test-id="bard-mode-menu-button"]',
  'input-area-v2 bard-mode-switcher button',
  'bard-mode-switcher button',
  'bard-mode-switcher [role="button"]',
  'button.gds-mode-switch-button',
  'button.input-area-switch',
  'model-picker button',
  'button[aria-label*="mode picker" i]',
  'button[aria-label*="模式选择器"]',
  'button[aria-haspopup="menu"][aria-label*="model" i]',
  '[data-test-id*="mode-menu" i]',
  '[data-test-id*="model-picker" i]',
  'bard-mode-switcher',
];
const MODE_TOGGLE_SELECTORS = [
  'gem-segmented-button button', 'button.gem-segmented-button-action',
  'mat-button-toggle button', 'button[role="radio"]', 'button[aria-pressed]',
  '[role="tab"]', 'input-area-v2 button', '.input-area-container button',
];
const MODE_EXCLUDED_ANCESTOR = [
  'bard-sidenav', 'side-navigation-content', 'nav', '[role="navigation"]',
  'user-query', 'message-content', 'model-response', 'conversation-list',
  '[data-test-id="all-conversations"]',
].join(',');
const MODEL_MENU_SELECTORS = [
  '.cdk-overlay-container .mat-mdc-menu-panel', 'gem-menu[data-visible="true"]',
  'bard-mode-switcher-menu', '[role="menu"]', '[role="listbox"]',
];
const MODEL_ITEM_SELECTORS = [
  'gem-menu-item', '[role="menuitemradio"]', '[data-test-id^="bard-mode-option-"]',
  '[role="menuitem"]', 'button.mat-mdc-menu-item',
].join(',');
const CONVERSATION_PATH_RE = /^\/(?:u\/\d+\/)?(?:app\/(?!tasks(?:\/|$))[^/?#]+|app\/tasks\/[^/?#]+|gem\/[^/?#]+\/[^/?#]+|notebook\/[^/?#]+)\/?$/;
const THINK_TRIGGER_RE = /^(thinking\s*(?:level|effort)|reasoning\s*(?:level|effort)|思考等[级級]|思考强度|思考深度)/i;
const THINK_RES = { low: /^(low|minimal|低|极简)\b/i, medium: /^(medium|中|标准)\b/i, high: /^(high|max|xhigh|高|最高)\b/i };

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function vis(el) {
  if (!el || el.hidden || el.getAttribute('aria-hidden') === 'true') return false;
  if (el.closest && el.closest('[hidden],[aria-hidden="true"],[inert]')) return false;
  try {
    const s = getComputedStyle(el);
    if (s && (s.display === 'none' || s.visibility === 'hidden')) return false;
  } catch (e) {}
  if (document.hidden) return true;
  if (el.getClientRects && el.getClientRects().length === 0) return false;
  return true;
}
function disabled(el) { return !el || el.disabled || el.getAttribute('aria-disabled') === 'true'; }
function findVis(sel, root) {
  const r = root || document;
  for (const s of sel) {
    for (const n of r.querySelectorAll(s)) { if (vis(n)) return n; }
  }
  return null;
}
function pickerText(node) {
  const parts = [];
  const walk = (n) => {
    if (!n) return;
    if (n.nodeType === 3) { const t = String(n.textContent || '').trim(); if (t) parts.push(t); return; }
    if (n.nodeType !== 1) return;
    const tag = String(n.tagName || '').toLowerCase();
    const cls = typeof n.className === 'string' ? n.className : '';
    if (tag === 'mat-icon' || tag === 'svg' || cls.includes('mat-icon') || n.getAttribute('aria-hidden') === 'true') return;
    for (const c of Array.from(n.childNodes || [])) walk(c);
  };
  walk(node);
  return parts.join(' ');
}
function clickEl(el) {
  if (!el) return;
  try {
    const view = typeof window !== 'undefined' ? window : null;
    const down = { bubbles: true, cancelable: true, composed: true, view, button: 0, buttons: 1 };
    const up = { bubbles: true, cancelable: true, composed: true, view, button: 0, buttons: 0 };
    if (typeof PointerEvent === 'function') {
      el.dispatchEvent(new PointerEvent('pointerdown', Object.assign({ pointerId: 1, pointerType: 'mouse', isPrimary: true }, down)));
    }
    if (typeof MouseEvent === 'function') {
      el.dispatchEvent(new MouseEvent('mousedown', down));
    }
    if (typeof PointerEvent === 'function') {
      el.dispatchEvent(new PointerEvent('pointerup', Object.assign({ pointerId: 1, pointerType: 'mouse', isPrimary: true }, up)));
    }
    if (typeof MouseEvent === 'function') {
      el.dispatchEvent(new MouseEvent('mouseup', up));
    }
  } catch (e) {}
  try { el.click(); } catch (e) {
    try { el.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, composed: true })); } catch (e2) {}
  }
}
function extractConversationUrl(raw) {
  try {
    const u = new URL(raw || location.href);
    if (u.protocol !== 'https:' || u.hostname !== 'gemini.google.com') return null;
    if (!CONVERSATION_PATH_RE.test(u.pathname)) return null;
    return 'https://gemini.google.com' + u.pathname.replace(/\/+$/, '');
  } catch (e) { return null; }
}
function classifyMode(el) {
  const raw = [pickerText(el), el.getAttribute('aria-label'), el.getAttribute('title'), el.getAttribute('data-test-id')].filter(Boolean).join('\n');
  if (!raw || /new\s*chat|temporary\s*chat|新对话|新對話/i.test(raw)) return null;
  for (let line of raw.split(/\r?\n/)) {
    line = String(line || '').trim();
    if (!/^(task|tasks|chat)$/i.test(line)) line = line.replace(/^[a-z]+_[a-z0-9_]*$/i, '').replace(/^[a-z]{6,}$/, '');
    line = line.replace(/\b(beta|new|preview)\b/gi, '').trim();
    if (!line) continue;
    if (/^(?:switch to\s*)?(task|tasks|任务|任務)(?:\s*(?:mode|模式))?$/i.test(line)) return 'task';
    if (/^(?:switch to\s*)?(chat|对话|對話|聊天)(?:\s*(?:mode|模式))?$/i.test(line)) return 'chat';
  }
  return null;
}
function modeControls() {
  const out = [], seen = new Set();
  for (const s of MODE_TOGGLE_SELECTORS) {
    for (const el of document.querySelectorAll(s)) {
      if (seen.has(el) || el.closest(MODE_EXCLUDED_ANCESTOR) || !vis(el)) continue;
      seen.add(el);
      const m = classifyMode(el);
      if (m) out.push({ el, mode: m });
    }
  }
  return out;
}
function activeCtrl(el) {
  for (const n of [el, el.parentElement, el.closest('gem-segmented-button, mat-button-toggle')].filter(Boolean)) {
    if (n.getAttribute('aria-pressed') === 'true' || n.getAttribute('aria-selected') === 'true' || n.getAttribute('aria-checked') === 'true') return true;
    const cls = typeof n.className === 'string' ? n.className : '';
    if (/(?:^|[-_])(selected|active|checked)$/i.test(cls)) return true;
  }
  return false;
}
async function ensureMode(mode) {
  if (!mode || mode === 'auto') return true;
  const found = await pollUntil(() => { const f = modeControls(); return f.length ? f : null; }, 3500, 120);
  if (!found) return mode !== 'task';
  if (found.some((c) => c.mode === mode && activeCtrl(c.el))) return true;
  const target = found.find((c) => c.mode === mode);
  if (!target) return mode !== 'task';
  clickEl(target.el);
  const ok = await pollUntil(() => modeControls().some((c) => c.mode === mode && activeCtrl(c.el)) ? true : null, 1200, 100);
  return Boolean(ok);
}
async function pollUntil(fn, ms, step) {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    const v = await fn();
    if (v) return v;
    await sleep(step || 120);
  }
  return null;
}
function matchesModel(cand, text) {
  if (!cand || !text) return false;
  const esc = cand.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  return new RegExp('(^|\\s|\\d\\s)' + esc + '(\\s|$)', 'i').test(String(text).replace(/\s+/g, ' ').trim());
}
function menuItems() {
  for (const s of MODEL_MENU_SELECTORS) {
    for (const menu of document.querySelectorAll(s)) {
      if (!vis(menu)) continue;
      const items = Array.from(menu.querySelectorAll(MODEL_ITEM_SELECTORS)).filter((el) => vis(el) && !el.disabled && el.getAttribute('aria-disabled') !== 'true' && !String(el.className || '').includes('disabled'));
      if (items.length) return { menu, items };
    }
  }
  return null;
}
function isThinkRow(t) { return THINK_TRIGGER_RE.test(t) || THINK_RES.low.test(t) || THINK_RES.medium.test(t) || THINK_RES.high.test(t); }
async function ensureModel(modelCsv, thinking, softThink) {
  const cands = String(modelCsv || '').split(',').map((s) => s.trim()).filter(Boolean);
  if (!cands.length && !thinking) return true;
  const btn = await pollUntil(() => findVis(MODEL_SWITCHER_SELECTORS), 5000, 150);
  if (!btn) return true; // soft fallback: use currently selected model
  const cur = pickerText(btn) || btn.getAttribute('aria-label') || '';
  if (cands.length && !cands.some((c) => matchesModel(c, cur))) {
    clickEl(btn);
    const mi = await pollUntil(() => menuItems(), 1800, 120);
    if (!mi) return true;
    let hit = null;
    for (const c of cands) {
      hit = mi.items.find((el) => !isThinkRow(pickerText(el) || el.textContent) && matchesModel(c, pickerText(el) || el.textContent));
      if (hit) break;
    }
    if (hit) {
      clickEl(hit);
      await sleep(250);
    } else {
      document.activeElement && document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      return true;
    }
  }
  if (thinking && THINK_RES[thinking]) {
    const re = THINK_RES[thinking];
    if (!re.test(cur)) {
      let mi = menuItems() || (await (async () => { clickEl(btn); return pollUntil(() => menuItems(), 1200, 120); })());
      if (mi) {
        let items = mi.items.filter((el) => re.test(pickerText(el) || el.textContent));
        if (!items.length) {
          const trig = mi.items.find((el) => THINK_TRIGGER_RE.test(pickerText(el) || el.textContent));
          if (trig) { clickEl(trig); await sleep(250); items = mi.items.filter((el) => re.test(pickerText(el) || el.textContent)); }
        }
        if (items.length) clickEl(items[0]);
        else document.activeElement && document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
      }
    }
  }
  return true;
}
function editorText(el) { return String(el.innerText || el.textContent || '').trim(); }
function clearDraft(el) {
  el.focus();
  try {
    const sel = document.getSelection();
    const range = document.createRange();
    range.selectNodeContents(el);
    sel.removeAllRanges(); sel.addRange(range);
    document.execCommand('delete', false, null);
  } catch (e) {}
  if (editorText(el)) { el.textContent = ''; el.dispatchEvent(new InputEvent('input', { bubbles: true })); }
}
function fillText(el, text) {
  el.focus();
  try {
    const sel = document.getSelection();
    const range = document.createRange();
    range.selectNodeContents(el); range.collapse(false);
    sel.removeAllRanges(); sel.addRange(range);
    if (document.execCommand('insertText', false, text)) {
      if (editorText(el).length > 0) return true;
    }
  } catch (e) {}
  el.textContent = text;
  el.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: text }));
  return editorText(el).length > 0;
}
async function ensureMention(mention) {
  mention = String(mention || '').trim().replace(/^@+/, '').trim();
  if (!mention) return false;
  const input = findVis(INPUT_SELECTORS);
  if (!input) return false;
  input.focus();
  try { document.execCommand('insertText', false, '@'); } catch (e) { input.textContent = '@'; }
  input.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: '@' }));
  await sleep(180);
  try { document.execCommand('insertText', false, mention); } catch (e) {}
  input.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: mention }));
  const needle = mention.toLowerCase();
  const sel = '.at-mentions-v2-item, [data-test-id*="mention"], .cdk-overlay-container [role="option"], .cdk-overlay-container [role="menuitem"], .cdk-overlay-container mat-option, .cdk-overlay-container mat-list-item';
  const hit = await pollUntil(() => {
    for (const el of document.querySelectorAll(sel)) {
      if (vis(el) && String(el.textContent || '').toLowerCase().includes(needle)) return el;
    }
    return null;
  }, 3000, 150);
  if (!hit) { clearDraft(input); return false; }
  clickEl(hit);
  const chipSel = '[data-at-mention-chip="true"], .inline-chip-pill, [data-chip-raw-text], [data-mention], .ql-mention, [contenteditable="false"][class*="chip"], [contenteditable="false"][class*="mention"], mat-chip';
  let chip = await pollUntil(() => input.querySelector(chipSel), 1200, 150);
  if (!chip) {
    try { input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true })); } catch (e) {}
    chip = await pollUntil(() => input.querySelector(chipSel), 1000, 150);
  }
  if (!chip) { clearDraft(input); return false; }
  try {
    const selObj = document.getSelection();
    const range = document.createRange();
    range.selectNodeContents(input); range.collapse(false);
    selObj.removeAllRanges(); selObj.addRange(range);
    document.execCommand('insertText', false, ' ');
  } catch (e) {}
  return true;
}
function responseNodes() {
  const mr = Array.from(document.querySelectorAll('model-response'));
  if (mr.length) return mr;
  return Array.from(document.querySelectorAll('message-content'));
}
function toMarkdown(root) {
  if (!root) return '';
  const clone = root.cloneNode(true);
  const knownLangs = { python: 'python', py: 'python', go: 'go', golang: 'go', typescript: 'typescript', ts: 'ts', javascript: 'javascript', js: 'js', bash: 'bash', shell: 'bash', sh: 'bash', json: 'json', c: 'c', 'c++': 'cpp', cpp: 'cpp', java: 'java', rust: 'rust', html: 'html', css: 'css', sql: 'sql', yaml: 'yaml', yml: 'yaml', markdown: 'markdown', kotlin: 'kotlin', swift: 'swift', ruby: 'ruby', php: 'php' };
  const langSlug = (raw) => {
    const s = String(raw || '').trim().toLowerCase().replace(/\s+/g, ' ');
    if (!s || /copy|复制|복사|コードをコピー/i.test(s)) return '';
    const first = s.split(/\s+/)[0];
    if (knownLangs[first]) return knownLangs[first];
    if (/^[a-z0-9+#-]{1,20}$/.test(first)) return first;
    return '';
  };
  clone.querySelectorAll('code-block, .code-block, pre').forEach((cb) => {
    const pre = cb.tagName && cb.tagName.toLowerCase() === 'pre' ? cb : cb.querySelector('pre');
    if (!pre || pre.getAttribute('data-alma-lang')) return;
    const cands = cb.querySelectorAll('[data-test-id="code-language"], .code-block-decoration span, .code-block-header span, .code-block-header');
    for (const el of cands) {
      const lg = langSlug(el.textContent);
      if (lg) { pre.setAttribute('data-alma-lang', lg); break; }
    }
  });
  clone.querySelectorAll('button, [role="button"], mat-icon, svg, .code-block-header, .code-block-decoration, sources-carousel-inline, source-footnote, [data-test-id*="citation"], .citation-marker, model-thoughts, [class*="thoughts"], [aria-hidden="true"]').forEach((n) => {
    if (n.tagName && n.tagName.toLowerCase() === 'pre') return;
    n.remove();
  });
  const walk = (node, listDepth) => {
    if (node.nodeType === 3) return String(node.textContent || '').replace(/\u00a0/g, ' ');
    if (node.nodeType !== 1) return '';
    const tag = node.tagName.toLowerCase();
    if (tag === 'br') return '\n';
    const BT = String.fromCharCode(96), FENCE = BT + BT + BT;
    if (tag === 'code' && node.parentElement && node.parentElement.tagName.toLowerCase() !== 'pre') return BT + node.textContent + BT;
    if (tag === 'pre') {
      const codeEl = node.querySelector('code');
      const cls = codeEl ? String(codeEl.className || '') : '';
      const m = cls.match(/(?:language-|lang-)([a-z0-9+#-]+)/i);
      const lang = node.getAttribute('data-alma-lang') || (m ? m[1] : '');
      const txt = (codeEl || node).textContent || '';
      return '\n\n' + FENCE + lang + '\n' + txt.replace(/\n+$/, '') + '\n' + FENCE + '\n\n';
    }
    if (/^h[1-6]$/.test(tag)) {
      const n = parseInt(tag.slice(1), 10);
      return '\n\n' + '#'.repeat(n) + ' ' + kids(node, listDepth).trim() + '\n\n';
    }
    if (tag === 'strong' || tag === 'b') return '**' + kids(node, listDepth) + '**';
    if (tag === 'em' || tag === 'i') return '*' + kids(node, listDepth) + '*';
    if (tag === 'a') {
      const href = node.getAttribute('href') || '';
      const label = kids(node, listDepth).trim();
      if (!label) return '';
      if (!href || href.startsWith('javascript:')) return label;
      return '[' + label + '](' + href + ')';
    }
    if (tag === 'ul') return '\n' + Array.from(node.children).map((li) => '  '.repeat(listDepth) + '- ' + walk(li, listDepth + 1).trim()).join('\n') + '\n\n';
    if (tag === 'ol') return '\n' + Array.from(node.children).map((li, i) => '  '.repeat(listDepth) + (i + 1) + '. ' + walk(li, listDepth + 1).trim()).join('\n') + '\n\n';
    if (tag === 'li') return kids(node, listDepth) + '\n';
    if (tag === 'p') return '\n\n' + kids(node, listDepth).trim() + '\n\n';
    if (tag === 'blockquote') return '\n\n> ' + kids(node, listDepth).trim().replace(/\n/g, '\n> ') + '\n\n';
    if (tag === 'tr') {
      const cells = Array.from(node.children).map((c) => walk(c, 0).trim().replace(/\|/g, '\\|'));
      return cells.length ? '| ' + cells.join(' | ') + ' |\n' : '';
    }
    if (tag === 'table') {
      const rows = Array.from(node.querySelectorAll('tr')).map((tr) => walk(tr, 0)).filter(Boolean);
      if (rows.length > 1) {
        const ncols = (rows[0].match(/\|/g) || []).length - 1;
        rows.splice(1, 0, '| ' + Array(Math.max(1, ncols)).fill('---').join(' | ') + ' |\n');
      }
      return '\n\n' + rows.join('') + '\n';
    }
    if (tag === 'thead' || tag === 'tbody' || tag === 'tfoot') return kids(node, listDepth);
    return kids(node, listDepth);
  };
  const kids = (n, d) => Array.from(n.childNodes || []).map((c) => walk(c, d)).join('');
  return walk(clone, 0).replace(/[ \t]+\n/g, '\n').replace(/\n{3,}/g, '\n\n').trim();
}
function appendImmersiveReport(freshNodes, mainMd) {
  const panels = [];
  for (const n of freshNodes || []) {
    if (n.querySelectorAll) {
      for (const p of n.querySelectorAll('immersive-panel deep-research-immersive-panel #extended-response-markdown-content, structured-content-container[data-test-id="deep-research-block"]')) panels.push(p);
    }
  }
  if (!panels.length) {
    for (const p of document.querySelectorAll('immersive-panel deep-research-immersive-panel #extended-response-markdown-content')) {
      if (vis(p)) panels.push(p);
    }
  }
  for (const p of panels) {
    const md = toMarkdown(p);
    if (md && md.length > mainMd.length + 200 && !mainMd.includes(md.slice(0, 120))) {
      return (mainMd ? mainMd + '\n\n' : '') + md;
    }
  }
  return mainMd;
}
function stopButton() { return findVis(STOP_SELECTORS); }
function sendOrVoiceReady() {
  const s = findVis(SEND_BUTTON_SELECTORS);
  if (s && !disabled(s)) return true;
  const mic = findVis(['button[aria-label*="voice" i]', 'button[aria-label*="microphone" i]', 'button[aria-label*="语音"]', 'button[aria-label*="語音"]']);
  return Boolean(mic);
}
function approveMcpButtons() {
  const scopes = Array.from(document.querySelectorAll('model-response, [class*="tool-card"], [class*="mcp"], [data-test-id*="tool"], [data-test-id*="mcp"]'));
  const seen = new Set();
  let clicked = 0;
  const re = /^(allow|always allow|run|approve|允许|允许运行|运行|批准|確認|确认)(?:\s*\(?[1-9]?\)?)?$/i;
  for (const scope of scopes) {
    if (!vis(scope)) continue;
    for (const b of scope.querySelectorAll('button, [role="button"]')) {
      if (seen.has(b) || !vis(b) || disabled(b)) continue;
      seen.add(b);
      const t = String(b.innerText || b.textContent || '').trim();
      if (re.test(t)) { clickEl(b); clicked++; }
    }
  }
  return clicked;
}
`

// buildSendScript returns the async IIFE that switches mode/model, attaches
// the @connector chip when configured, fills the prompt and clicks Send, then
// waits briefly for the conversation URL.
func buildSendScript(prompt, mode, modelCsv, thinking, mention string) string {
	cfg, _ := json.Marshal(map[string]string{
		"prompt": prompt, "mode": mode, "model": modelCsv, "thinking": thinking, "mention": mention,
	})
	return `(async function(){
` + domHelpersJS + `
const CFG = ` + string(cfg) + `;
const report = (o) => JSON.stringify(o);
const AUTH_ERR = 'auth_required: Browser profile is not signed in to gemini.google.com. Sign in on your computer (or via Remote Browser on your phone), or select another Browser Profile in Settings -> Providers -> Gemini Web.';
const isAuthGate = () => location.hostname.includes('accounts.google.com') || (!findVis(INPUT_SELECTORS) && Boolean(document.querySelector('a[href*="accounts.google.com/ServiceLogin"]')));
const isMentionAuthGate = () => Boolean(document.querySelector('a[href*="accounts.google.com/ServiceLogin"]')) || /로그인|ログインしてください|请先登录|請先登入|sign in to try/i.test(String(document.body && document.body.innerText || ''));
if (isAuthGate()) return report({ ok: false, error: AUTH_ERR });
const input0 = await pollUntil(() => findVis(INPUT_SELECTORS) || (isAuthGate() ? document.documentElement : null), 12000, 200);
if (isAuthGate() || !input0 || input0 === document.documentElement) {
  if (isAuthGate() || location.hostname.includes('accounts.google.com')) return report({ ok: false, error: AUTH_ERR });
  return report({ ok: false, error: 'input_not_found' });
}
await ensureMode(CFG.mode);
await ensureModel(CFG.model, CFG.thinking, true);
const input = (await pollUntil(() => findVis(INPUT_SELECTORS), 5000, 150)) || input0;
const baselineCount = responseNodes().length;
const prevUrl = extractConversationUrl(location.href);
clearDraft(input);
let mentionConfirmed = false;
if (CFG.mention) {
  const cleanMention = String(CFG.mention || '').trim().replace(/^@+/, '').trim();
  mentionConfirmed = await ensureMention(cleanMention);
  if (!mentionConfirmed) {
    if (isMentionAuthGate()) return report({ ok: false, error: AUTH_ERR });
    return report({ ok: false, error: 'mention_not_confirmed: @' + cleanMention });
  }
}
// Fill prompt after chip without destroying chip nodes.
input.focus();
let filled = false;
try {
  const sel = document.getSelection();
  const range = document.createRange();
  range.selectNodeContents(input); range.collapse(false);
  sel.removeAllRanges(); sel.addRange(range);
  filled = Boolean(document.execCommand('insertText', false, CFG.prompt));
} catch (e) {}
if (!filled || editorText(input).length < Math.min(CFG.prompt.length, 4)) {
  filled = fillText(input, CFG.prompt);
}
if (!filled) return report({ ok: false, error: 'input_fill_failed' });
await sleep(250);
let send = findVis(SEND_BUTTON_SELECTORS);
if (send && disabled(send)) {
  input.dispatchEvent(new InputEvent('input', { bubbles: true, inputType: 'insertText', data: CFG.prompt }));
  send = (await pollUntil(() => { const s = findVis(SEND_BUTTON_SELECTORS); return s && !disabled(s) ? s : null; }, 3000, 150)) || send;
}
if (!send || disabled(send)) {
  try { input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', code: 'Enter', keyCode: 13, bubbles: true, cancelable: true })); } catch (e) {}
} else {
  clickEl(send);
}
// For an existing conversation the URL is already present; for a new chat
// poll up to 6s for location.pathname to become a conversation URL.
let convUrl = null;
const urlEnd = Date.now() + 6000;
while (Date.now() < urlEnd) {
  const u = extractConversationUrl(location.href);
  if (u) { convUrl = u; break; }
  await sleep(150);
}
return report({
  ok: true,
  baselineCount,
  conversationUrl: convUrl || prevUrl,
  mentionConfirmed,
  url: location.href,
  model: pickerText(findVis(MODEL_SWITCHER_SELECTORS) || document.body).slice(0, 80),
});
})()`
}

// buildPollScript is the lightweight 350ms poller (synchronous IIFE).
func buildPollScript(baselineCount int, autoApprove bool) string {
	return `(function(){
` + domHelpersJS + `
const BASE = ` + fmt.Sprintf("%d", baselineCount) + `;
const APPROVE = ` + (func() string {
		if autoApprove {
			return "true"
		}
		return "false"
	})() + `;
const ERROR_BANNER_RE = /reached your (?:usage )?limit|quota exceeded|try again later|已达到.*上限|已達.*上限|しばらくしてからもう一度/i;
const ERROR_BANNER_SELECTORS = ['.mat-mdc-snack-bar-container', '[role="alert"]', '.error-message', 'model-response [class*="error"]'];
function errorBanner() {
  if (!ERROR_BANNER_RE) return '';
  for (const sel of ERROR_BANNER_SELECTORS) {
    for (const el of document.querySelectorAll(sel)) {
      if (!vis(el)) continue;
      const t = String(el.innerText || el.textContent || '').trim();
      if (t && ERROR_BANNER_RE.test(t)) return t.slice(0, 300);
    }
  }
  return '';
}
const nodes = responseNodes();
const fresh = nodes.slice(Math.min(BASE, nodes.length));
let reasoning = '', markdown = '';
for (const n of fresh) {
  const thoughts = n.matches && n.matches('model-thoughts') ? [n] : Array.from(n.querySelectorAll('model-thoughts, [data-test-id*="thoughts"]'));
  const tParts = thoughts.map((t) => String(t.innerText || t.textContent || '').replace(/^Thoughts?\\s*/i, '').trim()).filter(Boolean);
  if (tParts.length) reasoning += tParts.join('\n');
  const contents = n.matches && n.matches('message-content') ? [n] : Array.from(n.querySelectorAll('message-content'));
  const roots = contents.length ? contents : [n];
  for (const r of roots) {
    const md = toMarkdown(r);
    if (md) markdown += (markdown ? '\n\n' : '') + md;
  }
}
markdown = appendImmersiveReport(fresh, markdown);
const stop = stopButton();
const toolBusy = Array.from(document.querySelectorAll('model-response [class*="loading"], model-response mat-spinner, model-response [role="progressbar"]')).some((el) => vis(el));
let approved = 0;
if (APPROVE) approved = approveMcpButtons();
const stop = stopButton();
const errBanner = (markdown === '' && !stop) ? errorBanner() : '';
return JSON.stringify({
  url: location.href,
  conversationUrl: extractConversationUrl(location.href),
  count: nodes.length,
  reasoning: reasoning,
  text: markdown,
  stopVisible: Boolean(stop),
  sendReady: sendOrVoiceReady(),
  toolBusy: toolBusy || approved > 0,
  approved: approved,
  errorBanner: errBanner,
});
})()`
}

// stopScript clicks Gemini Web's Stop button on abort.
func stopScript() string {
	return `(function(){
` + domHelpersJS + `
const b = stopButton();
if (b) { clickEl(b); return JSON.stringify({ stopped: true }); }
return JSON.stringify({ stopped: false });
})()`
}

// statusScript checks the tab is on gemini.google.com with a live composer.
func statusScript() string {
	return `(function(){
` + domHelpersJS + `
const inp = findVis(INPUT_SELECTORS);
return JSON.stringify({
  ok: Boolean(inp) && location.hostname === 'gemini.google.com',
  url: location.href,
  host: location.hostname,
  hasInput: Boolean(inp),
  title: document.title || '',
});
})()`
}
