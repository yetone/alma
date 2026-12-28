import { describe, expect, it } from 'vitest';
import { buildElicitationResponseContent, parseAskUserQuestionElicitation, parseAskUserQuestionPermissionOptions } from './acp-ask-user-question';

// agy acp's ask_question, as `agy acp` 1.5.22 sends it (Discord: tovelo).
const agyRequest = {
    mode: 'form',
    message: 'The agent has 2 questions.',
    requestedSchema: {
        type: 'object',
        properties: {
            q1: {
                type: 'string',
                title: '距离计算结果需要什么精度？',
                oneOf: [
                    { const: '1', title: '(Recommended) 保留 2 位小数' },
                    { const: '2', title: '保留 4 位小数' },
                ],
            },
            q1_other: { type: 'string', title: 'Other', description: 'Optional free-form answer to: 距离计算结果需要什么精度？' },
            q2: {
                type: 'string',
                title: '结果希望使用哪种输出格式？',
                oneOf: [
                    { const: '1', title: '纯数字文本' },
                    { const: '2', title: 'JSON 格式' },
                ],
            },
            q2_other: { type: 'string', title: 'Other', description: 'Optional free-form answer to: 结果希望使用哪种输出格式？' },
        },
    },
};

// acp-extension-claude's AskUserQuestion.
const claudeRequest = {
    mode: 'form',
    message: 'Which database?',
    requestedSchema: {
        type: 'object',
        properties: {
            question_0: {
                type: 'string',
                title: 'Database',
                oneOf: [
                    { const: 'SQLite', title: 'SQLite — embedded, one file' },
                    { const: 'Postgres', title: 'Postgres' },
                ],
            },
            question_0_custom: { type: 'string', title: 'Other' },
        },
    },
};

describe('agy ask_question elicitation', () => {
    it('shows each question and its options by their titles', () => {
        const parsed = parseAskUserQuestionElicitation(agyRequest)!;
        expect(parsed.questions.map(q => q.question)).toEqual(['距离计算结果需要什么精度？', '结果希望使用哪种输出格式？']);
        expect(parsed.questions.map(q => q.header)).toEqual(['', '']);
        expect(parsed.questions[0].options.map(o => o.label)).toEqual(['(Recommended) 保留 2 位小数', '保留 4 位小数']);
        expect(parsed.customFieldKeys).toEqual(['q1_other', 'q2_other']);
    });

    it("answers with the option's const, and a typed answer in the _other field", () => {
        const parsed = parseAskUserQuestionElicitation(agyRequest)!;
        const content = buildElicitationResponseContent(parsed, [{ selected: [], custom: '精度要 6 位小数' }, { selected: ['JSON 格式'] }]);
        // A typed answer in q1 is not one of its consts: agy records "User Skipped".
        expect(content).toEqual({ q1_other: '精度要 6 位小数', q2: '2' });
    });
});

// MiniMax Code's ask_user, as `mcode acp` sends it (yetone/alma#334).
const minimaxPermission = {
    sessionId: 'mvs_0764a420a2294f4e93ba97189c361974',
    toolCall: { toolCallId: 'ask_4fbd4cf4a1dd3732c320ebff', title: '你更喜欢哪种水果？', kind: 'other', status: 'pending' },
    options: [
        { optionId: 'questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt1', name: '苹果', kind: 'allow_once' },
        { optionId: 'questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt2', name: '香蕉', kind: 'allow_once' },
        { optionId: 'questionnaire:ask_4fbd4cf4a1dd3732c320ebff:cancel', name: 'Reply in chat instead', kind: 'reject_once' },
    ],
};

describe('option-style permission requests (MiniMax Code ask_user)', () => {
    it('shows the question title and the option names, mapping each back to its optionId', () => {
        const parsed = parseAskUserQuestionPermissionOptions(minimaxPermission)!;
        expect(parsed.question).toEqual({
            header: '',
            question: '你更喜欢哪种水果？',
            multiSelect: false,
            allowCustomAnswer: false,
            options: [{ label: '苹果' }, { label: '香蕉' }],
        });
        expect(parsed.optionIds).toEqual({
            苹果: 'questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt1',
            香蕉: 'questionnaire:ask_4fbd4cf4a1dd3732c320ebff:q1_d14a4421_opt2',
        });
        expect(parsed.rejectOptionId).toBe('questionnaire:ask_4fbd4cf4a1dd3732c320ebff:cancel');
    });

    it('detects the heuristic without the questionnaire: prefix (kind other, two distinct allow_once)', () => {
        const parsed = parseAskUserQuestionPermissionOptions({
            toolCall: { toolCallId: 'ask-1', title: 'Pick one', kind: 'other' },
            options: [
                { optionId: 'a', name: 'Alpha', kind: 'allow_once' },
                { optionId: 'b', name: 'Beta', kind: 'allow_once' },
                { optionId: 'r', name: 'No', kind: 'reject_once' },
            ],
        })!;
        expect(parsed.question.options.map(o => o.label)).toEqual(['Alpha', 'Beta']);
        expect(parsed.optionIds).toEqual({ Alpha: 'a', Beta: 'b' });
        expect(parsed.rejectOptionId).toBe('r');
    });

    it('leaves ordinary tool approvals and ambiguous requests to the allow/deny dialog', () => {
        const cases = [
            {
                toolCall: { toolCallId: 'tc-1', title: 'Bash', kind: 'execute' },
                options: [
                    { optionId: 'o-once', name: 'Allow', kind: 'allow_once' },
                    { optionId: 'o-always', name: 'Always', kind: 'allow_always' },
                    { optionId: 'o-rej', name: 'Deny', kind: 'reject_once' },
                ],
            },
            {
                toolCall: { toolCallId: 'tc-2', title: 'Q', kind: 'other' },
                options: [
                    { optionId: 'a', name: 'Alpha', kind: 'allow_once' },
                    { optionId: 'r', name: 'No', kind: 'reject_once' },
                ],
            },
            {
                toolCall: { toolCallId: 'tc-3', title: 'Q', kind: 'other' },
                options: [
                    { optionId: 'a', name: 'Same', kind: 'allow_once' },
                    { optionId: 'b', name: 'Same', kind: 'allow_once' },
                ],
            },
            {
                toolCall: { toolCallId: 'tc-4', kind: 'other' },
                options: [
                    { optionId: 'a', name: 'Alpha', kind: 'allow_once' },
                    { optionId: 'b', name: 'Beta', kind: 'allow_once' },
                ],
            },
            {
                toolCall: { toolCallId: 'tc-5', title: 'Q', kind: 'other' },
                options: [{ optionId: 'questionnaire:x:cancel', name: 'Reply in chat instead', kind: 'reject_once' }],
            },
        ];
        for (const c of cases) {
            expect(parseAskUserQuestionPermissionOptions(c)).toBeNull();
        }
    });
});

describe('Claude AskUserQuestion elicitation', () => {
    it('keeps the const as the label and the titled description', () => {
        const parsed = parseAskUserQuestionElicitation(claudeRequest)!;
        expect(parsed.questions[0]).toMatchObject({ header: 'Database', question: 'Which database?' });
        expect(parsed.questions[0].options).toEqual([{ label: 'SQLite', description: 'embedded, one file' }, { label: 'Postgres' }]);
        expect(buildElicitationResponseContent(parsed, [{ selected: ['SQLite'] }])).toEqual({ question_0: 'SQLite' });
        expect(buildElicitationResponseContent(parsed, [{ selected: [], custom: 'DuckDB' }])).toEqual({ question_0_custom: 'DuckDB' });
    });
});
