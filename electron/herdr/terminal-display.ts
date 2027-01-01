/** Defaults a shell can query with OSC 10 and 11. Only pass the two colors on to Core. */
export type TerminalDisplay = { fg: string; bg: string };

export function terminalDisplay(value: unknown): TerminalDisplay | undefined {
    if (!value || typeof value !== 'object') return;
    const { fg, bg } = value as { fg?: unknown; bg?: unknown };
    const rgb = (v: unknown): v is string => typeof v === 'string' && /^#[0-9a-f]{6}$/i.test(v);
    if (rgb(fg) && rgb(bg)) return { fg, bg };
}
