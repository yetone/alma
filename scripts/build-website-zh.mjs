#!/usr/bin/env node
// Builds website/zh/index.html, the Chinese landing page at alma.now/zh/.
//
// website/index.html stays the one source: its English markup is the default
// and its inline `ZH` dictionary is what the language toggle applies in the
// browser. This script applies that same dictionary ahead of time, so the
// Chinese text is in the HTML a search engine fetches, under its own URL
// (hreflang points the two pages at each other). Run by the deploy workflow
// before wrangler uploads website/; the output is not committed.

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const src = path.join(root, 'website', 'index.html');
const out = path.join(root, 'website', 'zh', 'index.html');

let html = fs.readFileSync(src, 'utf8');

function must(cond, what) {
    if (!cond) throw new Error(`build-website-zh: ${what}`);
}

function replaceOnce(from, to, what) {
    must(html.includes(from), `could not find ${what}`);
    html = html.replace(from, () => to);
}

// ---- The dictionary, read from the page's own script ----
const zhStart = html.indexOf('const ZH = {');
must(zhStart >= 0, 'no `const ZH = {` in index.html');
const zhEnd = html.indexOf('\n            };', zhStart);
must(zhEnd >= 0, 'no end to the ZH dictionary');
const ZH = new Function(`return ${html.slice(zhStart + 'const ZH = '.length, zhEnd + '\n            }'.length)};`)();

// ---- Apply it to every [data-i18n] element ----
const openTag = /<([a-zA-Z][\w-]*)\b[^>]*\bdata-i18n="([^"]+)"[^>]*>/g;
const missing = [];
let result = '';
let last = 0;
for (let m; (m = openTag.exec(html)); ) {
    const [tag, name, key] = m;
    const innerStart = m.index + tag.length;
    // Find the matching close tag, counting nested elements of the same name.
    const scan = new RegExp(`<(/?)${name}\\b[^>]*>`, 'g');
    scan.lastIndex = innerStart;
    let depth = 1;
    let innerEnd = -1;
    for (let s; (s = scan.exec(html)); ) {
        depth += s[1] ? -1 : 1;
        if (depth === 0) {
            innerEnd = s.index;
            break;
        }
    }
    must(innerEnd >= 0, `no closing </${name}> for data-i18n="${key}"`);
    if (!(key in ZH)) {
        missing.push(key);
        continue;
    }
    result += html.slice(last, innerStart) + ZH[key];
    last = innerEnd;
    openTag.lastIndex = innerEnd;
}
html = result + html.slice(last);
if (missing.length) console.warn(`build-website-zh: left in English (no ZH entry): ${missing.join(', ')}`);

// ---- Head: language, URL, title and descriptions ----
const TITLE = 'Alma — 最好用的 herdr 图形客户端（Mac、Windows、Linux、iPhone、Android）';
const DESC =
    'Alma 本身就是强大的 AI Agent harness，也是 macOS、Windows、Linux、iPhone 和 Android 上的 herdr 图形客户端：每个 Claude Code、Codex 和 pi Agent 都显示为干净的对话，谁在等你一目了然，在电脑或手机上点一下就能回复。还支持所有主流 AI 模型、Skills、MCP、内置浏览器和真正属于你的记忆。免费下载。';
const SHORT = '最好用的 herdr 图形客户端：每个编程 Agent 都是一段干净的对话，支持 Mac、Windows、Linux、iPhone 和 Android。';
const KEYWORDS =
    'herdr, herdr 客户端, herdr 图形界面, herdr GUI, herdr 桌面客户端, herdr iPhone, herdr Android, herdr Windows, herdr Linux, herdr macOS, Claude Code 客户端, Codex 客户端, pi, 编程 Agent, AI 编程, Alma';
const attr = s => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;');

replaceOnce('<html lang="en">', '<html lang="zh-CN" data-lang="zh">', '<html lang="en">');
html = html.replace(/<title>[^<]*<\/title>/, `<title>${attr(TITLE)}</title>`);
html = html.replace(/(<meta\s+name="description"\s+content=")[^"]*(")/, `$1${attr(DESC)}$2`);
html = html.replace(/(<meta\s+name="keywords"\s+content=")[^"]*(")/, `$1${attr(KEYWORDS)}$2`);
html = html.replace(/(<meta\s+(?:property="og:title"|name="twitter:title")\s+content=")[^"]*(")/g, `$1${attr(TITLE)}$2`);
html = html.replace(/(<meta\s+(?:property="og:description"|name="twitter:description")\s+content=")[^"]*(")/g, `$1${attr(SHORT)}$2`);
html = html.replace(/(<meta\s+(?:property="og:image:alt"|name="twitter:image:alt")\s+content=")[^"]*(")/g, `$1Alma，herdr 图形客户端$2`);
html = html.replace(/(<meta\s+(?:property="og:image"|name="twitter:image")\s+content="https:\/\/alma\.now\/assets\/)og-alma\.png(")/g, '$1og-alma-zh.png$2');
replaceOnce('<link rel="canonical" href="https://alma.now/" />', '<link rel="canonical" href="https://alma.now/zh/" />', 'canonical');
html = html.replace(/(<meta\s+(?:property="og:url"|name="twitter:url")\s+content=")https:\/\/alma\.now\/(")/g, '$1https://alma.now/zh/$2');
replaceOnce('<meta property="og:locale" content="en_US" />', '<meta property="og:locale" content="zh_CN" />', 'og:locale');
replaceOnce('<meta property="og:locale:alternate" content="zh_CN" />', '<meta property="og:locale:alternate" content="en_US" />', 'og:locale:alternate');

// ---- Structured data: the FAQ in Chinese, matching the visible answers ----
const strip = s => s.replace(/<[^>]+>/g, '');
const faq = [];
for (let i = 1; `faq.q${i}` in ZH; i++) {
    faq.push({ '@type': 'Question', name: strip(ZH[`faq.q${i}`]), acceptedAnswer: { '@type': 'Answer', text: strip(ZH[`faq.a${i}`]) } });
}
must(faq.length > 0, 'no faq.q* entries in ZH');
const faqLd = /<script type="application\/ld\+json">\s*\{\s*"@context": "https:\/\/schema\.org",\s*"@type": "FAQPage"[\s\S]*?<\/script>/;
must(faqLd.test(html), 'no FAQPage JSON-LD');
const faqJson = JSON.stringify({ '@context': 'https://schema.org', '@type': 'FAQPage', inLanguage: 'zh-CN', mainEntity: faq }, null, 4).replace(/\n/g, '\n        ');
html = html.replace(faqLd, () => `<script type="application/ld+json">\n        ${faqJson}\n        </script>`);

// ---- What the script would otherwise fix up after load ----
html = html.replace(/<a href="\/docs\/"( data-docs)/g, '<a href="/docs/zh/"$1');
html = html.replace(/<a href="\/docs\/contributors"( data-contributors)/g, '<a href="/docs/zh/contributors"$1');
html = html.replace(/<a href="\/docs\/app-privacy"( data-app-privacy)/g, '<a href="/docs/zh/app-privacy"$1');
html = html.replace(/<a href="\/docs\/privacy"( data-privacy)/g, '<a href="/docs/zh/privacy"$1');
replaceOnce('<span id="hero-download-label">Download for macOS</span>', '<span id="hero-download-label">下载 macOS 版</span>', 'hero download label');
replaceOnce('aria-label="Switch language">中文</button>', 'aria-label="Switch to English">EN</button>', 'language toggle');
replaceOnce(
    '<a href="/zh/" hreflang="zh-CN" lang="zh-CN" data-lang-link>中文</a>',
    '<a href="/" hreflang="en" lang="en" data-lang-link>English</a>',
    'footer language link'
);

fs.mkdirSync(path.dirname(out), { recursive: true });
fs.writeFileSync(out, html);
console.log(`build-website-zh: wrote ${path.relative(root, out)} (${faq.length} FAQ entries)`);
