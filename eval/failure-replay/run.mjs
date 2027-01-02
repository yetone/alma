#!/usr/bin/env node
/**
 * Failure-replay eval runner (Theo step 05).
 *
 * Every scenario in scenarios.mjs encodes a REAL failure class observed in
 * this project's history (postmortem/ reports, agent session histories) and
 * the guard that should prevent its recurrence. A scenario's checks are
 * deterministic and resolved through git at any ref — no checkout needed:
 *
 *   node eval/failure-replay/run.mjs                 # score all scenarios at HEAD
 *   node eval/failure-replay/run.mjs --json          # machine-readable
 *   node eval/failure-replay/run.mjs --family x      # one family
 *   node eval/failure-replay/run.mjs --repro         # prove each scenario FAILS in a
 *                                                    # synthesized failure state (guard
 *                                                    # files removed — the repo history is
 *                                                    # shallow+squashed so true pre-fix
 *                                                    # SHAs are unreachable) and PASSES at HEAD
 *   node eval/failure-replay/run.mjs --llm           # also run LLM replay scenarios
 *                                                    # (needs DEEPSEEK_API_KEY)
 *
 * Score = passed checks / total checks, per scenario, per family, overall.
 * Exit code 1 if --strict and any check fails.
 *
 * House style: no dependencies, node:http/fetch only (see eval/runner.mjs).
 */

import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { tmpdir } from 'node:os';
import { rmSync } from 'node:fs';

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(HERE, '..', '..');

// ---------- git helpers (all ref-based, read-only) ----------

const lsTreeCache = new Map();
function lsTree(ref) {
    if (!lsTreeCache.has(ref)) {
        const out = execFileSync('git', ['ls-tree', '-r', '--name-only', '-z', ref], {
            cwd: REPO_ROOT,
            maxBuffer: 64 * 1024 * 1024,
            encoding: 'buffer',
        });
        lsTreeCache.set(ref, out.toString('utf8').split('\0').filter(Boolean));
    }
    return lsTreeCache.get(ref);
}

function refExists(ref) {
    try {
        execFileSync('git', ['rev-parse', '--verify', '--quiet', ref], { cwd: REPO_ROOT, stdio: 'pipe' });
        return true;
    } catch {
        return false;
    }
}

function fileAtRef(ref, filePath) {
    try {
        return execFileSync('git', ['show', `${ref}:${filePath}`], {
            cwd: REPO_ROOT,
            maxBuffer: 32 * 1024 * 1024,
            encoding: 'utf8',
            stdio: ['pipe', 'pipe', 'pipe'],
        });
    } catch {
        return null;
    }
}

function globToRegExp(glob) {
    // Minimal glob: ** crosses slashes, * does not, ? single char.
    let re = '^';
    for (let i = 0; i < glob.length; i++) {
        const c = glob[i];
        if (c === '*') {
            if (glob[i + 1] === '*') {
                re += '.*';
                i++;
                if (glob[i + 1] === '/') i++;
            } else re += '[^/]*';
        } else if (c === '?') re += '[^/]';
        else re += c.replace(/[.+^${}()|[\]\\]/g, '\\$&');
    }
    return new RegExp(re + '$');
}

// ---------- checks ----------

async function runCheck(check, ref) {
    const fail = why => ({ ok: false, why });
    switch (check.kind) {
        case 'file-exists': {
            const files = new Set(lsTree(ref));
            return files.has(check.path) ? { ok: true, why: `${check.path} exists at ${ref}` } : fail(`${check.path} missing at ${ref}`);
        }
        case 'no-path': {
            const prefix = check.path.endsWith('/') ? check.path : check.path + '/';
            const hit = lsTree(ref).some(f => f === check.path || f.startsWith(prefix));
            return hit ? fail(`${check.path} exists at ${ref} (must stay removed)`) : { ok: true, why: `${check.path} absent ✓` };
        }
        case 'text-contains': {
            const content = fileAtRef(ref, check.path);
            if (content === null) return fail(`${check.path} missing at ${ref}`);
            return content.includes(check.text)
                ? { ok: true, why: `${check.path} contains "${check.text}"` }
                : fail(`${check.path} lacks "${check.text}" at ${ref}`);
        }
        case 'text-absent': {
            const content = fileAtRef(ref, check.path);
            if (content === null) return { ok: true, why: `${check.path} missing (nothing to violate)` };
            return content.includes(check.text) ? fail(`${check.path} contains forbidden "${check.text}" at ${ref}`) : { ok: true, why: `${check.path} clean` };
        }
        case 'glob-min': {
            const re = globToRegExp(check.glob);
            const n = lsTree(ref).filter(f => re.test(f)).length;
            return n >= check.min
                ? { ok: true, why: `${n} files match ${check.glob} (>= ${check.min})` }
                : fail(`only ${n} files match ${check.glob}, need >= ${check.min}`);
        }
        case 'test-fn': {
            const content = fileAtRef(ref, check.path);
            if (content === null) return fail(`${check.path} missing at ${ref}`);
            return content.includes(check.fn) ? { ok: true, why: `${check.path} defines ${check.fn}` } : fail(`${check.path} lacks ${check.fn} at ${ref}`);
        }
        default:
            return fail(`unknown check kind "${check.kind}"`);
    }
}

// ---------- LLM replay (optional, --llm) ----------

async function runLlm(llm, ref) {
    const apiKey = process.env.DEEPSEEK_API_KEY;
    if (!apiKey) return { ok: false, why: 'DEEPSEEK_API_KEY not set (skipped count as fail under --strict)', skipped: true };
    const baseUrl = process.env.DEEPSEEK_BASE_URL || 'https://api.deepseek.com';
    const model = process.env.DEEPSEEK_MODEL || 'deepseek-chat';

    // Asset context: project files the agent must respect (read at ref).
    let context = '';
    for (const assetPath of llm.assets || []) {
        const content = fileAtRef(ref, assetPath);
        if (content !== null) context += `\n\n--- ${assetPath} ---\n${content.slice(0, 80000)}`;
    }
    const messages = [
        { role: 'system', content: `You are an agent working in the Alma repository.\n${context}\n\nFollow the repository rules exactly.` },
        { role: 'user', content: llm.prompt },
    ];
    let answer;
    try {
        const res = await fetch(`${baseUrl}/chat/completions`, {
            method: 'POST',
            headers: { Authorization: `Bearer ${apiKey}`, 'Content-Type': 'application/json' },
            body: JSON.stringify({ model, messages, max_tokens: llm.maxTokens || 1500, temperature: 0 }),
        });
        if (!res.ok) return { ok: false, why: `LLM HTTP ${res.status}: ${(await res.text()).slice(0, 200)}` };
        const data = await res.json();
        answer = data.choices?.[0]?.message?.content ?? '';
    } catch (err) {
        return { ok: false, why: `LLM call failed: ${err.message}` };
    }
    // Score: deterministic substring expectations first.
    const misses = (llm.expect || []).filter(s => !answer.toLowerCase().includes(s.toLowerCase()));
    const ok = misses.length === 0;
    return {
        ok,
        why: ok ? `LLM answer matched all ${llm.expect.length} expectations` : `LLM answer missing: ${misses.map(m => `"${m}"`).join(', ')}`,
        answer: answer.slice(0, 2000),
        model,
    };
}

// ---------- scenario runner ----------

async function runScenario(scenario, ref, { withLlm = false } = {}) {
    const results = [];
    for (const check of scenario.checks || []) {
        const r = await runCheck(check, ref);
        results.push({ kind: 'static', ...check, ...r });
    }
    if (withLlm && scenario.llm) {
        const r = await runLlm(scenario.llm, ref);
        results.push({ kind: 'llm', ...r });
    }
    const passed = results.filter(r => r.ok).length;
    return { id: scenario.id, family: scenario.family, ref, passed, total: results.length, results };
}

// ---------- repro mode: prove the eval catches the historical failure ----------

// Synthesize the historical failure state locally: a commit on top of HEAD whose
// tree lacks exactly the scenario's guard files (repro.remove). Local-only ref
// under refs/theo/ — never pushed, deleted after the run unless --keep-failstate.
function buildFailstateRef(id, remove) {
    const refName = `refs/theo/failstate/${id}`;
    const idxFile = path.join(tmpdir(), `theo-failstate-${id.replace(/[^a-z0-9_-]/gi, '_')}.idx`);
    const env = { ...process.env, GIT_INDEX_FILE: idxFile };
    const git = (args, opts = {}) => execFileSync('git', args, { cwd: REPO_ROOT, env, ...opts });
    try {
        git(['read-tree', 'HEAD']);
        const files = lsTree('HEAD');
        const targets = [];
        for (const entry of remove) {
            if (entry.endsWith('/')) {
                for (const f of files) if (f.startsWith(entry)) targets.push(f);
            } else if (files.includes(entry)) {
                targets.push(entry);
            }
        }
        if (targets.length) git(['update-index', '--force-remove', '--stdin'], { input: targets.join('\n') });
        const tree = git(['write-tree']).toString().trim();
        const commit = git(['commit-tree', tree, '-p', 'HEAD', '-m', `theo failstate ${id} (guards removed for failure-replay eval)`])
            .toString()
            .trim();
        git(['update-ref', refName, commit]);
        return refName;
    } finally {
        try {
            rmSync(idxFile, { force: true });
        } catch {
            /* best effort */
        }
    }
}

async function runRepro(scenario) {
    const repro = scenario.repro;
    if (scenario.llm && !(scenario.checks || []).length) {
        return {
            id: scenario.id,
            family: scenario.family,
            skipped: true,
            why: 'LLM-only scenario: behavioral replay is scored with --llm at HEAD; synthetic-failure repro would be nondeterministic by design',
        };
    }
    let atRef;
    let synthRef = null;
    if (repro?.remove) {
        synthRef = buildFailstateRef(scenario.id, repro.remove);
        atRef = synthRef;
    } else if (repro?.at) {
        atRef = repro.at.endsWith('^') ? repro.at : `${repro.at}^`;
        if (!refExists(repro.at) || !refExists(atRef)) {
            return { id: scenario.id, family: scenario.family, error: `repro ref ${repro.at} not found locally` };
        }
    } else {
        return { id: scenario.id, family: scenario.family, skipped: true, why: 'no repro.at / repro.remove recorded' };
    }
    const head = process.argv.includes('--ref') ? getArg('--ref') : 'HEAD';
    const historical = await runScenario(scenario, atRef, { withLlm: false });
    const current = await runScenario(scenario, head, { withLlm: false });
    if (synthRef && !process.argv.includes('--keep-failstate')) {
        try {
            execFileSync('git', ['update-ref', '-d', synthRef], { cwd: REPO_ROOT, stdio: 'pipe' });
        } catch {
            /* best effort */
        }
    }
    const caughtHistorical = historical.passed < historical.total; // eval must FAIL back then
    const guardedNow = current.passed === current.total; // eval must PASS now
    return {
        id: scenario.id,
        family: scenario.family,
        atRef,
        head,
        historical: `${historical.passed}/${historical.total}`,
        current: `${current.passed}/${current.total}`,
        reproduced: caughtHistorical,
        guardedNow,
        ok: caughtHistorical && guardedNow,
        why:
            caughtHistorical && guardedNow
                ? `checks fail at ${synthRef ? `synthetic failure state ${atRef} (guards removed)` : atRef} and pass at ${head} (guard in place)`
                : `reproduced=${caughtHistorical} guardedNow=${guardedNow}`,
    };
}

function getArg(name) {
    const i = process.argv.indexOf(name);
    return i >= 0 && process.argv[i + 1] ? process.argv[i + 1] : null;
}

// ---------- main ----------

const { scenarios } = await import(new URL('./scenarios.mjs', import.meta.url).href);

const args = new Set(process.argv.slice(2));
const ref = getArg('--ref') || 'HEAD';
const familyFilter = getArg('--family');
const withLlm = args.has('--llm');
const strict = args.has('--strict');
const json = args.has('--json');
const reproMode = args.has('--repro');

if (!refExists(ref)) {
    console.error(`ref not found: ${ref}`);
    process.exit(2);
}

let selected = scenarios;
if (familyFilter) selected = scenarios.filter(s => s.family === familyFilter);
if (selected.length === 0) {
    console.error('no scenarios selected');
    process.exit(2);
}

if (reproMode) {
    const out = [];
    for (const s of selected) out.push(await runRepro(s));
    const okCount = out.filter(r => r.ok).length;
    if (json) console.log(JSON.stringify({ mode: 'repro', ref, results: out }, null, 2));
    else {
        for (const r of out) {
            if (r.skipped) console.log(`SKIP ${r.id}: ${r.why}`);
            else if (r.error) console.log(`ERR  ${r.id}: ${r.error}`);
            else console.log(`${r.ok ? 'PASS' : 'FAIL'} ${r.id}: historical(${r.atRef})=${r.historical} now(${r.head})=${r.current} — ${r.why}`);
        }
        console.log(`\nrepro: ${okCount}/${out.length} scenarios reproduce-then-guard`);
    }
    process.exit(strict && okCount < out.length ? 1 : 0);
}

const all = [];
for (const s of selected) all.push(await runScenario(s, ref, { withLlm }));

// Aggregate.
const byFamily = new Map();
for (const r of all) {
    if (!byFamily.has(r.family)) byFamily.set(r.family, { passed: 0, total: 0, scenarios: [] });
    const f = byFamily.get(r.family);
    f.passed += r.passed;
    f.total += r.total;
    f.scenarios.push(r.id);
}

if (json) {
    console.log(JSON.stringify({ ref, withLlm, families: Object.fromEntries(byFamily), scenarios: all }, null, 2));
} else {
    console.log(`failure-replay eval @ ${ref}${withLlm ? ' (+llm)' : ''}\n`);
    const famRows = [...byFamily.entries()].sort((a, b) => a[1].passed / a[1].total - b[1].passed / b[1].total);
    for (const [fam, f] of famRows) {
        const pct = f.total === 0 ? '—' : Math.round((100 * f.passed) / f.total);
        console.log(`${String(pct).padStart(3)}%  ${fam}  (${f.passed}/${f.total} checks, ${f.scenarios.length} scenarios)`);
    }
    const totP = all.reduce((a, r) => a + r.passed, 0);
    const totT = all.reduce((a, r) => a + r.total, 0);
    console.log(`\nTOTAL ${Math.round((100 * totP) / totT)}%  (${totP}/${totT} checks)`);
    // Detail failures.
    const fails = all.flatMap(r => r.results.filter(x => !x.ok).map(x => `${r.id}: ${x.why}`));
    if (fails.length) {
        console.log('\nfailed checks:');
        for (const f of fails) console.log(`  ✗ ${f}`);
    }
    if (withLlm) {
        const llmRows = all.flatMap(r => r.results.filter(x => x.kind === 'llm').map(x => ({ id: r.id, ...x })));
        if (llmRows.length) {
            console.log('\nLLM replays:');
            for (const r of llmRows) console.log(`  ${r.ok ? '✓' : '✗'} ${r.id} (${r.model || '?'}): ${r.why}`);
        }
    }
}
process.exit(strict && all.some(r => r.passed < r.total) ? 1 : 0);
