import { describe, expect, it } from 'vitest';
import { SAME_TOOL_CALL_MAX, createRepeatedToolCallGuard } from './repeatedToolCall';

type ReplayPart = {
    type: 'tool-Bash';
    toolCallId: string;
    state: 'output-available';
    input: { command: string };
    output: { stdout: string; exitCode: number; durationMs: number };
};

/*
 * GitHub issue #547 reports one 610-call Bash turn. The issue publishes the
 * count and representative command families, but not the private raw parts
 * payload. This keeps a deterministic replay of that public incident shape,
 * including drifting inputs and repeated status results, without copying any
 * user data into the repository.
 */
function reported547Replay(): ReplayPart[] {
    return Array.from({ length: 610 }, (_, i) => {
        const target = i % 2 === 0 ? 1 : 2;
        const command =
            i % 3 === 0
                ? `alma lead read ${target} --limit 400 2>&1 | grep -c "PASS"`
                : i % 3 === 1
                  ? `alma lead status 2>&1 | ${i % 4 === 1 ? 'grep -c "done"' : 'tail -2'}`
                  : `alma lead read ${target} --limit 400 2>&1 | sed -n '${600 - (i % 17)}p'`;
        return {
            type: 'tool-Bash',
            toolCallId: `issue-547-${i}`,
            state: 'output-available',
            input: { command },
            output: { stdout: i % 3 === 0 ? '0' : i % 3 === 1 ? 'idle' : `line ${i % 17}`, exitCode: 0, durationMs: 1 + (i % 9) },
        };
    });
}

describe('public incident replay for GitHub #547', () => {
    it('stops the reported 610-call Bash turn at the same-tool backstop', () => {
        const parts = reported547Replay();
        const guard = createRepeatedToolCallGuard();
        let stoppedAt = -1;

        // Feed cumulative snapshots like a streaming message. The guard's
        // call-id set makes each snapshot idempotent across replays.
        for (let end = 1; end <= parts.length; end++) {
            if (guard.check(parts.slice(0, end))) {
                stoppedAt = end;
                break;
            }
        }

        expect(parts).toHaveLength(610);
        expect(stoppedAt).toBe(SAME_TOOL_CALL_MAX);
    });
});
