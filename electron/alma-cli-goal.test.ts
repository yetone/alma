/**
 * `alma goal` called a paused goal "active" and "running", so a person or a
 * script reading it waited for a turn that would never come (GitHub: #1678).
 * The states are isGoalRunning's: finished, else paused, else active.
 */
import { execFile } from 'node:child_process';
import { createServer } from 'node:http';
import path from 'node:path';
import { promisify } from 'node:util';
import { describe, expect, it } from 'vitest';
import type { GoalState } from './goal';

const execFileAsync = promisify(execFile);
const cliPath = path.resolve(process.cwd(), 'bin/alma');
// 20 s short of the whole minute, so a slow start of the CLI still rounds to it.
const minutesAgo = (n: number) => Date.now() - n * 60_000 + 20_000;

/** What `alma goal` prints for a thread whose goal is `goal`. */
async function showGoal(goal: GoalState | null): Promise<string[]> {
    const server = createServer((req, res) => {
        const found = req.method === 'GET' && req.url === '/api/threads/t1/goal';
        res.writeHead(found ? 200 : 404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify(found ? { goal } : { error: 'unexpected' }));
    });
    await new Promise<void>(resolve => server.listen(0, '127.0.0.1', resolve));
    const addr = server.address();
    if (!addr || typeof addr === 'string') throw new Error('no port');
    try {
        const { stdout } = await execFileAsync(process.execPath, [cliPath, 'goal', '--thread', 't1'], {
            env: { ...process.env, ALMA_API_URL: `http://127.0.0.1:${addr.port}` },
        });
        return stdout.trimEnd().split('\n');
    } finally {
        await new Promise<void>(resolve => server.close(() => resolve()));
    }
}

describe('alma goal', () => {
    it('a goal at work is active and running', async () => {
        const goal: GoalState = { condition: 'tests pass', setAt: minutesAgo(57), turnsEvaluated: 2, lastReason: 'One test fails.' };
        expect(await showGoal(goal)).toEqual(['active: tests pass', '  2 turn(s) evaluated, running 57m', '  last check: One test fails.']);
    });

    it('a goal paused by hand is paused, not running', async () => {
        const goal: GoalState = { condition: 'tests pass', setAt: minutesAgo(57), turnsEvaluated: 2, pausedAt: minutesAgo(12) };
        expect(await showGoal(goal)).toEqual(['paused: tests pass', '  2 turn(s) evaluated, paused 12m ago']);
    });

    it('a goal the evaluator gave up on is paused, and says why', async () => {
        const lastReason = 'Paused: the evaluator could not judge the goal after 3 retries (Evaluator unavailable.) Resume the goal to check again.';
        const goal: GoalState = { condition: 'tests pass', setAt: minutesAgo(57), turnsEvaluated: 0, pausedAt: minutesAgo(5), lastReason };
        expect(await showGoal(goal)).toEqual(['paused: tests pass', '  0 turn(s) evaluated, paused 5m ago', `  last check: ${lastReason}`]);
    });

    it('a finished goal says how long it ran, not that it still runs', async () => {
        const setAt = minutesAgo(57);
        const goal: GoalState = { condition: 'tests pass', setAt, turnsEvaluated: 3, achievedAt: setAt + 10 * 60_000 };
        expect(await showGoal(goal)).toEqual(['finished: tests pass', '  3 turn(s) evaluated, ran 10m']);
    });

    it('finished wins over paused, as it does on the server', async () => {
        const setAt = minutesAgo(57);
        const goal: GoalState = { condition: 'tests pass', setAt, turnsEvaluated: 3, pausedAt: minutesAgo(50), achievedAt: setAt + 10 * 60_000 };
        expect((await showGoal(goal))[0]).toBe('finished: tests pass');
    });

    it('a thread without a goal says so', async () => {
        expect(await showGoal(null)).toEqual(['No goal set']);
    });
});
