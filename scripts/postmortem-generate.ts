#!/usr/bin/env npx tsx

/**
 * Post-release Postmortem Generator
 *
 * This script analyzes fix commits in a release and generates new postmortem reports.
 *
 * Uses the DeepSeek API (OpenAI-compatible Chat Completions endpoint).
 *
 * Usage:
 *   DEEPSEEK_API_KEY=xxx npx tsx scripts/postmortem-generate.ts [base_ref] [head_ref]
 *
 * Example:
 *   npx tsx scripts/postmortem-generate.ts v0.0.200 v0.0.205
 */

import OpenAI from 'openai';
import { execSync } from 'child_process';
import * as fs from 'fs';
import * as path from 'path';

const POSTMORTEM_DIR = path.join(process.cwd(), 'postmortem');

// DeepSeek is OpenAI-compatible via its Chat Completions endpoint.
const DEEPSEEK_BASE_URL = process.env.DEEPSEEK_BASE_URL || 'https://api.deepseek.com';
const DEEPSEEK_MODEL = process.env.DEEPSEEK_MODEL || 'deepseek-v4-pro';

function createClient(): OpenAI {
    return new OpenAI({
        apiKey: process.env.DEEPSEEK_API_KEY,
        baseURL: DEEPSEEK_BASE_URL,
    });
}

interface CommitInfo {
    hash: string;
    shortHash: string;
    message: string;
    diff: string;
    fullDiff: string;
    date: string;
    files: string[];
}

interface PostmortemCategory {
    title: string;
    commits: CommitInfo[];
    severity: string;
}

function getFixCommitsBetween(baseRef: string, headRef: string): CommitInfo[] {
    try {
        const output = execSync(`git log --oneline --grep="fix" ${baseRef}..${headRef} 2>/dev/null || git log --oneline --grep="fix" -50`, {
            encoding: 'utf-8',
        });
        const lines = output.trim().split('\n').filter(Boolean);

        return lines.map(line => {
            const [shortHash, ...messageParts] = line.split(' ');
            const message = messageParts.join(' ');

            let diff = '';
            let fullDiff = '';
            let date = '';
            let files: string[] = [];
            let hash = shortHash;

            try {
                // Get full hash
                hash = execSync(`git rev-parse ${shortHash}`, {
                    encoding: 'utf-8',
                }).trim();

                // Get stat diff
                diff = execSync(`git show --stat ${shortHash}`, {
                    encoding: 'utf-8',
                    maxBuffer: 1024 * 1024,
                }).slice(0, 3000);

                // Get full diff for code analysis
                fullDiff = execSync(`git show -p ${shortHash}`, {
                    encoding: 'utf-8',
                    maxBuffer: 5 * 1024 * 1024,
                }).slice(0, 15000);

                // Get date
                date = execSync(`git show -s --format=%ci ${shortHash}`, {
                    encoding: 'utf-8',
                }).trim();

                // Get changed files
                const filesOutput = execSync(`git show --name-only --format="" ${shortHash}`, {
                    encoding: 'utf-8',
                });
                files = filesOutput.trim().split('\n').filter(Boolean);
            } catch {
                // Ignore errors
            }

            return { hash, shortHash, message, diff, fullDiff, date, files };
        });
    } catch {
        return [];
    }
}

/**
 * The reports on origin/main as it is now, not as it was at checkout. Writing
 * one takes minutes, and people push theirs meanwhile, so a number that was
 * free in the checkout may be gone by the end (postmortem/863).
 */
function postmortemsOnMain(): string[] {
    try {
        execSync('git fetch --quiet origin main', { stdio: 'pipe' });
        return execSync('git ls-tree --name-only origin/main:postmortem', { encoding: 'utf-8' }).split('\n');
    } catch (error) {
        console.warn('⚠️ Could not read the numbers on origin/main:', error instanceof Error ? error.message : error);
        return [];
    }
}

function getNextPostmortemId(): number {
    if (!fs.existsSync(POSTMORTEM_DIR)) {
        fs.mkdirSync(POSTMORTEM_DIR, { recursive: true });
        return 1;
    }

    const files = [...fs.readdirSync(POSTMORTEM_DIR), ...postmortemsOnMain()].filter(f => f.match(/^\d{3,}-.*\.md$/));
    if (files.length === 0) return 1;

    const maxId = Math.max(
        ...files.map(f => {
            const match = f.match(/^(\d{3,})-/);
            return match ? parseInt(match[1], 10) : 0;
        })
    );

    return maxId + 1;
}

function loadSamplePostmortem(): string {
    // Load a high-quality postmortem as reference
    const sampleFiles = ['003-thread-switching-data-leakage.md', '025-chat-scroll-state.md', '004-chat-streaming-retry.md'];

    for (const filename of sampleFiles) {
        const filepath = path.join(POSTMORTEM_DIR, filename);
        if (fs.existsSync(filepath)) {
            return fs.readFileSync(filepath, 'utf-8');
        }
    }

    return '';
}

interface PostmortemCategoryRaw {
    titleChinese: string;
    titleEnglish: string;
    severity: string;
    commitHashes: string[];
}

async function categorizeCommits(commits: CommitInfo[]): Promise<(PostmortemCategory & { titleEnglish: string })[]> {
    const client = createClient();

    const commitsInfo = commits
        .slice(0, 50)
        .map(c => `[${c.shortHash}] ${c.message}\nDate: ${c.date}\nFiles: ${c.files.join(', ')}`)
        .join('\n\n---\n\n');

    const response = await client.chat.completions.create({
        model: DEEPSEEK_MODEL,
        max_tokens: 8192,
        response_format: { type: 'json_object' },
        messages: [
            {
                role: 'user',
                content: `You are an expert at analyzing software fix commits and categorizing them into incident groups.

## Fix Commits to Analyze
${commitsInfo}

## Task
Group these fix commits into logical incident categories. Each category should represent a coherent issue that required multiple fixes.

Criteria for grouping:
1. Related functionality or feature area
2. Similar root cause or symptom
3. Sequential fixes that build on each other
4. Commits fixing the same underlying issue

Respond in JSON format:
{
  "categories": [
    {
      "titleChinese": "中文标题（简短描述性标题）",
      "titleEnglish": "english-slug-for-filename",
      "severity": "P0|P1|P2|P3",
      "commitHashes": ["hash1", "hash2", ...]
    }
  ]
}

IMPORTANT for titleEnglish:
- Use lowercase kebab-case (e.g., "thread-switching-data-leakage", "chat-scroll-state")
- Keep it concise but descriptive (2-5 words)
- This will be used as the filename, so NO Chinese characters
- Examples: "gemini-attemptcompletion", "plugin-esbuild-build", "oauth-mcp-connection"

Severity levels:
- P0: Data security or complete feature failure
- P1: Major feature affected, impacts many users
- P2: Feature impaired but has workaround
- P3: Minor issue, limited impact

Only create categories with 2+ related commits. Single isolated fixes should be ignored.`,
            },
        ],
    });

    const text = response.choices[0]?.message?.content || '';

    try {
        const jsonMatch = text.match(/\{[\s\S]*\}/);
        if (jsonMatch) {
            const parsed = JSON.parse(jsonMatch[0]);
            const commitMap = new Map(commits.map(c => [c.shortHash, c]));

            return parsed.categories.map((cat: PostmortemCategoryRaw) => ({
                title: cat.titleChinese,
                titleEnglish: cat.titleEnglish,
                severity: cat.severity,
                commits: cat.commitHashes.map((h: string) => commitMap.get(h)).filter((c: CommitInfo | undefined): c is CommitInfo => c !== undefined),
            }));
        }
    } catch (e) {
        console.error('Failed to parse categories:', e);
    }

    return [];
}

async function generatePostmortem(category: PostmortemCategory & { titleEnglish: string }, id: number, samplePostmortem: string): Promise<string> {
    const client = createClient();

    // Prepare detailed commit information with full diffs
    const commitsDetail = category.commits
        .map(
            c => `### Commit \`${c.shortHash}\`: ${c.message}
**Date**: ${c.date}
**Files**: ${c.files.join(', ')}

<diff>
${c.fullDiff}
</diff>`
        )
        .join('\n\n---\n\n');

    // Create commit table for timeline
    const commitTable = category.commits
        .map(c => {
            const dateStr = c.date.split(' ')[0]; // Extract just the date part
            return `| ${dateStr} | ${c.message} | \`${c.shortHash}\` |`;
        })
        .join('\n');

    // Create commit reference table
    const commitRefTable = category.commits.map(c => `| \`${c.shortHash}\` | ${c.message} |`).join('\n');

    const response = await client.chat.completions.create({
        model: DEEPSEEK_MODEL,
        max_tokens: 16384,
        messages: [
            {
                role: 'user',
                content: `You are an expert at writing professional, detailed postmortem reports for software incidents.

## REFERENCE: High-Quality Sample Postmortem
Study this sample postmortem carefully. Your output should match this level of detail, structure, and professionalism:

<sample_postmortem>
${samplePostmortem.slice(0, 8000)}
</sample_postmortem>

## Incident Information
- **ID**: PM-${String(id).padStart(3, '0')}
- **Title (Chinese)**: ${category.title}
- **Title (English)**: ${category.titleEnglish}
- **Severity**: ${category.severity}
- **Number of Fixes**: ${category.commits.length}

## Commits Detail (with full diffs)
${commitsDetail}

## TASK
Write a comprehensive, professional postmortem report in **Chinese** that matches the quality and detail level of the sample above.

### REQUIRED STRUCTURE:

# Postmortem: ${category.title}

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-${String(id).padStart(3, '0')} |
| **严重级别** | ${category.severity} - [Chinese severity description] |
| **影响范围** | [Specific description of affected users/features based on the code changes] |
| **发生时间** | [Date range from commits] |
| **持续时间** | [Calculate duration from first to last fix commit] |
| **修复 Commits** | ${category.commits.length} 个 |

## 事故描述

[Write a detailed paragraph explaining:
- What went wrong (based on the fix commits)
- How it manifested to users
- The scope of the problem]

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
${commitTable}

## 根因分析

[For EACH significant problem found in the commits, create a section like this:]

### 问题 N: [Descriptive Problem Title]

**文件**: \`[filepath]\`

**问题**：[Detailed explanation of what was wrong]

\`\`\`typescript
// 问题代码
[Extract the BEFORE code from the diff - lines starting with -]
\`\`\`

**修复**：[Explanation of how it was fixed]

\`\`\`typescript
// 修复代码
[Extract the AFTER code from the diff - lines starting with +]
\`\`\`

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
${commitRefTable}

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
[List specific impacts based on the code changes]

## 经验教训

### 1. [Lesson Title]
[Detailed lesson with actionable items]

**行动项**: [Specific action to prevent recurrence]

[Add 2-3 lessons learned]

## 预防措施

### 短期
- [ ] [Specific short-term action item]
- [ ] [Another action item]

### 长期
- [ ] [Long-term architectural improvement]
- [ ] [Process improvement]

## 相关文档

[List all files mentioned in the commits]
- \`filepath1\` - [Brief description]
- \`filepath2\` - [Brief description]

---

### CRITICAL REQUIREMENTS:
1. **Extract actual code snippets** from the diffs - show real BEFORE/AFTER code
2. **Be specific** - use actual file names, function names, and line numbers from the commits
3. **Professional tone** - this is a formal incident report
4. **Chinese language** - all content should be in Chinese (except code and technical terms)
5. **Match sample quality** - your report should be as detailed and well-structured as the sample
6. **Include all commits** - reference every commit in the timeline and analysis
7. **Root cause analysis** - deeply analyze WHY the bug occurred, not just what was changed

Output ONLY the postmortem document, no additional commentary.`,
            },
        ],
    });

    return response.choices[0]?.message?.content || '';
}

function updateReadme(newReports: Array<{ id: number; title: string; severity: string; count: number }>): void {
    const readmePath = path.join(POSTMORTEM_DIR, 'README.md');
    if (!fs.existsSync(readmePath)) {
        return;
    }

    let content = fs.readFileSync(readmePath, 'utf-8');

    // Update report count
    const countMatch = content.match(/\*报告总数: (\d+)\*/);
    if (countMatch) {
        const newCount = parseInt(countMatch[1], 10) + newReports.length;
        content = content.replace(/\*报告总数: \d+\*/, `*报告总数: ${newCount}*`);
    }

    // Update date
    const today = new Date().toISOString().split('T')[0];
    content = content.replace(/\*最后更新: .+\*/, `*最后更新: ${today}*`);

    fs.writeFileSync(readmePath, content);
}

async function main() {
    const baseRef = process.argv[2];
    const headRef = process.argv[3] || 'HEAD';
    const dryRun = process.argv.includes('--dry-run');

    if (!baseRef) {
        console.error('Usage: npx tsx scripts/postmortem-generate.ts <base_ref> [head_ref] [--dry-run]');
        console.error('Example: npx tsx scripts/postmortem-generate.ts v0.0.200 v0.0.205');
        process.exit(1);
    }

    console.log(`🔍 Analyzing fix commits from ${baseRef} to ${headRef}...`);

    // Get fix commits
    const commits = getFixCommitsBetween(baseRef, headRef);
    console.log(`📝 Found ${commits.length} fix commits`);

    if (commits.length < 2) {
        console.log('✅ Not enough fix commits to generate postmortems (need at least 2)');
        process.exit(0);
    }

    // Dry run mode
    if (dryRun) {
        console.log('\n🔍 DRY RUN MODE - Skipping DeepSeek API call');
        console.log('\n📋 Fix commits to analyze:');
        commits.slice(0, 10).forEach(c => console.log(`   [${c.hash}] ${c.message}`));
        if (commits.length > 10) {
            console.log(`   ... and ${commits.length - 10} more`);
        }
        console.log(`\n📁 Next postmortem ID would be: PM-${String(getNextPostmortemId()).padStart(3, '0')}`);
        console.log('\n✅ Dry run complete');
        process.exit(0);
    }

    // Check for API key
    if (!process.env.DEEPSEEK_API_KEY) {
        console.error('\n❌ DEEPSEEK_API_KEY environment variable is not set');
        console.error('   Use --dry-run to test without API call');
        process.exit(1);
    }

    // Categorize commits
    console.log('🤖 Categorizing commits with DeepSeek...');
    const categories = await categorizeCommits(commits);
    console.log(`📊 Found ${categories.length} incident categories`);

    if (categories.length === 0) {
        console.log('✅ No incident categories identified');
        process.exit(0);
    }

    // Load sample postmortem for reference
    const samplePostmortem = loadSamplePostmortem();
    if (!samplePostmortem) {
        console.warn('⚠️ No sample postmortem found for reference');
    }

    // Generate postmortems
    let nextId = getNextPostmortemId();
    const newReports: Array<{ id: number; title: string; severity: string; count: number }> = [];

    for (const category of categories) {
        if (category.commits.length < 2) continue;

        console.log(`\n📝 Generating postmortem for: ${category.title}`);

        let postmortem = await generatePostmortem(category, nextId, samplePostmortem);
        if (!postmortem) continue;

        // The number may have gone to someone else's report while this one was written.
        const freeId = Math.max(nextId, getNextPostmortemId());
        if (freeId !== nextId) {
            const pad = (id: number) => String(id).padStart(3, '0');
            postmortem = postmortem.replaceAll(`PM-${pad(nextId)}`, `PM-${pad(freeId)}`);
            nextId = freeId;
        }

        // Generate filename using English slug
        const slug = category.titleEnglish
            .toLowerCase()
            .replace(/[^a-z0-9]+/g, '-')
            .replace(/^-|-$/g, '')
            .slice(0, 50);

        const filename = `${String(nextId).padStart(3, '0')}-${slug}.md`;
        const filepath = path.join(POSTMORTEM_DIR, filename);

        fs.writeFileSync(filepath, postmortem);
        console.log(`   ✅ Created: ${filename}`);

        newReports.push({
            id: nextId,
            title: category.title,
            severity: category.severity,
            count: category.commits.length,
        });

        nextId++;
    }

    // Update README
    if (newReports.length > 0) {
        updateReadme(newReports);
        console.log('\n📚 Updated README.md');
    }

    console.log(`\n✅ Generated ${newReports.length} new postmortem report(s)`);

    // Output summary for GitHub Actions
    if (process.env.GITHUB_OUTPUT) {
        const summary = newReports.map(r => `PM-${String(r.id).padStart(3, '0')}: ${r.title}`).join(', ');
        fs.appendFileSync(process.env.GITHUB_OUTPUT, `reports=${summary}\n`);
        fs.appendFileSync(process.env.GITHUB_OUTPUT, `count=${newReports.length}\n`);
    }
}

main().catch(err => {
    console.error('Error:', err);
    process.exit(1);
});
