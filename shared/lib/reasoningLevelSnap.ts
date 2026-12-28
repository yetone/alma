/**
 * Which listed thinking level a requested one is sent as. Shared by the
 * server (what a turn actually sends) and the model options dialog (the
 * mapping table it shows), so the two can never disagree.
 */
export const REASONING_LEVEL_ORDER = ['none', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'];

/** The nearest listed level; on a tie the higher one, so a turn never thinks less than asked. */
export function snapReasoningLevel(requested: string, levels: string[]): string {
    const listed = levels.filter(l => REASONING_LEVEL_ORDER.includes(l));
    const want = REASONING_LEVEL_ORDER.indexOf(requested);
    if (listed.length === 0 || listed.includes(requested) || want < 0) return requested;
    let best = listed[0];
    for (const l of listed) {
        const d = Math.abs(REASONING_LEVEL_ORDER.indexOf(l) - want);
        const bd = Math.abs(REASONING_LEVEL_ORDER.indexOf(best) - want);
        if (d < bd || (d === bd && REASONING_LEVEL_ORDER.indexOf(l) > REASONING_LEVEL_ORDER.indexOf(best))) best = l;
    }
    return best;
}
