/**
 * Path containment: "does this path stay inside that directory?"
 *
 * The bug this replaces is `resolved.startsWith(path.resolve(root))`. A plain
 * string prefix reads `/ws-evil/x` as inside `/ws`, so a request for
 * `../ws-evil/x` passed every check and wrote, renamed or deleted outside the
 * root. Containment is decided on `path.relative()` instead, which only
 * answers without a leading `..` when the target really is under the root.
 *
 * Lexical checks (`isPathWithin`, `joinWithin`) are enough when the root is a
 * directory the app manages. Where the tree under the root comes from someone
 * else (a git checkout can carry a symlink pointing anywhere), use
 * `realPathWithin`, which follows symlinks on the part of the path that exists.
 */
import fs from 'fs';
import path from 'path';

/**
 * True when `target` is `root` itself or lies under it. Both are resolved
 * first; `target` may be relative (to the cwd, like `path.resolve`).
 * `p` picks the path flavour — pass `path.posix` for remote workspaces.
 */
export function isPathWithin(root: string, target: string, p: typeof path = path): boolean {
    if (!root || !target) return false;
    const rel = p.relative(p.resolve(root), p.resolve(target));
    if (rel === '') return true;
    if (p.isAbsolute(rel)) return false; // another drive on Windows
    return rel !== '..' && !rel.startsWith('..' + p.sep);
}

/**
 * `path.join(root, ...segments)` resolved, or null when the result leaves
 * `root`. Keeps join semantics (an absolute segment is folded under the root,
 * as the workspace file routes have always done) and adds the containment
 * check those routes were missing.
 */
export function joinWithin(root: string, segments: string | string[], p: typeof path = path): string | null {
    const parts = Array.isArray(segments) ? segments : [segments];
    if (!root || parts.some(s => typeof s !== 'string' || s.includes('\0'))) return null;
    const full = p.resolve(p.join(root, ...parts));
    return isPathWithin(root, full, p) ? full : null;
}

export interface RealPathWithinOptions {
    /**
     * Follow symlinks only on the parent directory, not the leaf entry itself.
     * Use for operations that act on a link itself rather than its target
     * (rename, move, delete), matching server-go/internal/workspaces/contain.go.
     */
    leafAsIs?: boolean;
}

/**
 * Absolute path of the client-supplied `rel` inside a workspace, or null when
 * it would leave the workspace. A remote workspace always uses POSIX rules.
 * Local workspaces also enforce symlink-aware containment (including dangling
 * symlinks) so a link inside the workspace cannot reach outside it.
 * `allowRoot` lets the workspace folder itself through; operations that would
 * rename, copy, move or delete the whole workspace leave it off.
 */
export function resolveWorkspaceEntry(workspacePath: string, remote: boolean, rel: unknown, allowRoot = false, options?: RealPathWithinOptions): string | null {
    if (typeof rel !== 'string' || !rel) return null;
    const p = remote ? path.posix : path;
    const full = joinWithin(workspacePath, rel, p);
    if (full === null) return null;
    if (!allowRoot && full === p.resolve(workspacePath)) return null;
    if (!remote && realPathWithin(workspacePath, full, options) === null) return null;
    return full;
}

const MAX_SYMLINK_HOPS = 40;

function resolveRealLenient(target: string): string | null {
    let current = path.resolve(target);
    for (let hops = 0; hops < MAX_SYMLINK_HOPS; hops++) {
        let existing = current;
        const rest: string[] = [];
        let followedDangling = false;
        for (;;) {
            try {
                const real = fs.realpathSync.native(existing);
                return rest.length ? path.join(real, ...rest.reverse()) : real;
            } catch (err) {
                const code = (err as NodeJS.ErrnoException)?.code;
                if (code === 'ELOOP') return null;
                if (code === 'ENOENT' || code === 'ENOTDIR') {
                    try {
                        const st = fs.lstatSync(existing);
                        if (st.isSymbolicLink()) {
                            const linkTarget = fs.readlinkSync(existing);
                            const parent = path.dirname(existing);
                            const realParent = fs.realpathSync.native(parent);
                            const resolvedLink = path.resolve(realParent, linkTarget);
                            current = rest.length ? path.join(resolvedLink, ...rest.reverse()) : resolvedLink;
                            followedDangling = true;
                            break;
                        }
                    } catch {
                        // Truly does not exist as a symlink either; walk up to parent.
                    }
                }
                const parent = path.dirname(existing);
                if (parent === existing) return current;
                rest.push(path.basename(existing));
                existing = parent;
            }
        }
        if (!followedDangling) return current;
    }
    return null;
}

/**
 * Real path of `target` with symlinks followed on its longest existing
 * prefix (including dangling symlinks); the part that does not exist yet is
 * appended lexically. Lets a check see where a write to a path that is about
 * to be created would land.
 */
export function realPathLenient(target: string): string {
    return resolveRealLenient(target) ?? path.resolve(target);
}

/**
 * Symlink-aware containment: `target` (resolved against `root` when
 * relative) must stay inside `root` both lexically and after following
 * symlinks (including dangling symlinks). Returns the lexical absolute path
 * to operate on, or null.
 */
export function realPathWithin(root: string, target: string, options?: RealPathWithinOptions): string | null {
    if (!root || !target || target.includes('\0')) return null;
    const resolvedRoot = path.resolve(root);
    const full = path.resolve(resolvedRoot, target);
    if (!isPathWithin(resolvedRoot, full)) return null;
    const realRoot = resolveRealLenient(resolvedRoot);
    if (realRoot === null) return null;
    if (options?.leafAsIs && full !== resolvedRoot) {
        const realParent = resolveRealLenient(path.dirname(full));
        if (realParent === null) return null;
        return isPathWithin(realRoot, path.join(realParent, path.basename(full))) ? full : null;
    }
    const realTarget = resolveRealLenient(full);
    if (realTarget === null) return null;
    return isPathWithin(realRoot, realTarget) ? full : null;
}

/**
 * True for a single, ordinary path component: non-empty, not `.`/`..`, and
 * free of separators (either flavour) and NUL. Use it for ids and names that
 * become one file or directory name, such as a model id or a person's name.
 */
export function isSafePathSegment(name: unknown): name is string {
    return typeof name === 'string' && name.length > 0 && name !== '.' && name !== '..' && !/[\\/\0]/.test(name);
}

/**
 * The first of rel, "name 2.ext", "name 3.ext"… (in rel's folder) that
 * exists() says is free: Finder's rule for a dropped file that would land
 * on one already there. A folder or a dotfile keeps its whole name.
 */
export async function freeUploadName(rel: string, exists: (rel: string) => Promise<boolean>): Promise<string> {
    if (!(await exists(rel))) return rel;
    const slash = rel.lastIndexOf('/');
    const dir = slash >= 0 ? rel.slice(0, slash + 1) : '';
    const base = rel.slice(slash + 1);
    const dot = base.lastIndexOf('.');
    const stem = dot > 0 ? base.slice(0, dot) : base;
    const ext = dot > 0 ? base.slice(dot) : '';
    for (let n = 2; n < 1000; n++) {
        const cand = `${dir}${stem} ${n}${ext}`;
        if (!(await exists(cand))) return cand;
    }
    throw new Error(`No free name for ${rel}`);
}
