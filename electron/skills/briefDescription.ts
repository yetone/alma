/**
 * A skill's description cut for <other_skills>: its first non-empty line,
 * whitespace collapsed, at most 90 characters (code points) with an ellipsis.
 * server-go/internal/skills/turn.go briefDescription is the twin.
 */
export function briefSkillDescription(description: unknown): string {
    if (typeof description !== 'string') return '';
    const line =
        description
            .split('\n')
            .map(l => l.replace(/\s+/g, ' ').trim())
            .find(l => l !== '') ?? '';
    const chars = Array.from(line);
    return chars.length > 90 ? `${chars.slice(0, 89).join('').trimEnd()}…` : line;
}
