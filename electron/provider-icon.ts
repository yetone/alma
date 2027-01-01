// The icon a provider is drawn with in model pickers and lists. One rule
// for every client (desktop-native provIconFor, server-go providers.IconOf):
// the icon the user picked; otherwise Magpie's mark for anything that talks
// to Magpie — the preset (id "magpie", saved before it carried an icon) and
// any provider, of any type, whose base URL is Magpie's local gateway. The
// TrustedRouter preset has its own mark in the same way.

export const MAGPIE_ICON = 'magpie';
export const TRUSTEDROUTER_ICON = 'trustedrouter';

/** Says u is Magpie's local gateway on this computer (loopback, port 3425). */
export function atMagpieGateway(u: string | null | undefined): boolean {
    if (!u) return false;
    try {
        const x = new URL(u.trim());
        if (x.port !== '3425') return false;
        return ['127.0.0.1', 'localhost', '[::1]', '::1'].includes(x.hostname);
    } catch {
        return false;
    }
}

export function providerIconOf(p: { id?: string | null; icon?: string | null; baseURL?: string | null }): string | null {
    if (p.icon) return p.icon;
    if (p.id === 'magpie' || atMagpieGateway(p.baseURL)) return MAGPIE_ICON;
    if (p.id === 'trustedrouter') return TRUSTEDROUTER_ICON;
    return null;
}
