import { describe, expect, it } from 'vitest';
import { compileCustomRules, redactPII } from './piiRedactor';

describe('redactPII custom rules', () => {
    it('redacts what the user asked for — a phone number and an ID number', () => {
        const text = '联系 13812345678，身份证 11010519491231002X，订单 20261121';
        const { redacted, hits } = redactPII(text, { customRules: ['1[3-9]\\d{9}', '\\d{17}[\\dXx]'] });
        expect(redacted).toBe('联系 [REDACTED:CUSTOM]，身份证 [REDACTED:CUSTOM]，订单 20261121');
        expect(hits.CUSTOM).toBe(2);
    });

    it('takes a line that is not a regex as literal text', () => {
        const { redacted } = redactPII('project (secret) plan', { customRules: ['(secret'] });
        expect(redacted).toBe('project [REDACTED:CUSTOM]) plan');
    });

    it('skips blank lines and rules that only match nothing', () => {
        expect(compileCustomRules(['', '   '])).toHaveLength(0);
        const { redacted, hits } = redactPII('abc', { customRules: ['x*'] });
        expect(redacted).toBe('abc');
        expect(hits.CUSTOM).toBeUndefined();
    });

    it('keeps the built-in patterns working alongside', () => {
        const { redacted } = redactPII('key sk-abc123def456ghi789jkl012mno tel 13900000000', { customRules: ['1[3-9]\\d{9}'] });
        expect(redacted).toBe('key [REDACTED:API_KEY] tel [REDACTED:CUSTOM]');
    });
});

describe('redactPII built-in credential patterns', () => {
    it('redacts modern hyphenated sk- keys, GitHub fine-grained/OAuth tokens, and Slack tokens', () => {
        const samples = [
            'openai sk-proj-AbCdEf0123456789_xyz-9876543210',
            'anthropic sk-ant-api03-AbCdEf0123456789_xyz-9876543210',
            'openrouter sk-or-v1-0123456789abcdef0123456789abcdef',
            'gh fine-grained github_pat_11ABCDEFG0_abcdefghijklmnopqrstuvwxyz1234',
            'gh oauth gho_1234567890abcdefABCD1234',
            'slack user xoxp-1234567890-abcdef',
        ];
        for (const s of samples) {
            const { redacted, hits } = redactPII(s);
            expect(redacted, s).toContain('[REDACTED:API_KEY]');
            expect(hits.API_KEY, s).toBe(1);
        }
    });

    it('redacts Bearer JWTs as BEARER_TOKEN and standalone JWTs as JWT', () => {
        const bearerJwt = redactPII('auth: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.payload.signature');
        expect(bearerJwt.redacted).toBe('auth: [REDACTED:BEARER_TOKEN]');
        expect(bearerJwt.hits.BEARER_TOKEN).toBe(1);

        const jwt = redactPII('jwt: eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcDEF123456');
        expect(jwt.redacted).toBe('jwt: [REDACTED:JWT]');
        expect(jwt.hits.JWT).toBe(1);
    });

    it('leaves ordinary non-secret text untouched', () => {
        const text = 'short sk-test-123 and normal log output';
        const { redacted, hits } = redactPII(text);
        expect(redacted).toBe(text);
        expect(hits).toEqual({});
    });
});
