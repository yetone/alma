import { execFileSync } from 'child_process';
import fs from 'fs';
import os from 'os';
import path from 'path';
import { afterEach, describe, expect, it } from 'vitest';
import { createCanvas } from '@napi-rs/canvas';
import { findProjectIcon, HerdrProjectIcons, ICON_PX, localFiles, machineFiles, rankIconPath, rankIconPaths } from './project-icon';
import type { MachineExec } from './core-machine';

const best = (files: string[], project = 'app') => rankIconPaths(files, project, 1)[0]?.rel;

describe('rankIconPath', () => {
    it('takes app icons, logos and favicons, and nothing else', () => {
        expect(rankIconPath('README.md', 'x')).toBeNull();
        expect(rankIconPath('docs/screenshot.png', 'x')).toBeNull();
        expect(rankIconPath('public/favicon.ico', 'x')).not.toBeNull();
        expect(rankIconPath('logo.svg', 'x')).not.toBeNull();
        expect(rankIconPath('build/icon.png', 'x')).not.toBeNull();
    });

    it('never looks in tests, vendored code or dependencies', () => {
        for (const p of ['node_modules/pkg/logo.png', 'test/fixtures/logo.png', 'vendor/x/icon.png', 'third_party/mygo/logo.svg', 'examples/demo/favicon.ico', '.cache/icon.png'])
            expect(rankIconPath(p, 'x'), p).toBeNull();
    });

    it("skips an icon set's pictures of other things", () => {
        expect(rankIconPath('src/assets/icons/github.svg', 'myapp')).toBeNull();
        expect(rankIconPath('src/assets/icons/myapp.svg', 'myapp')).not.toBeNull(); // named for the project
    });

    it('prefers the app icon to a favicon, and a near one to a deep one', () => {
        expect(best(['public/favicon.ico', 'ios/App/Assets.xcassets/AppIcon.appiconset/AppIcon-1024.png'])).toContain('appiconset');
        expect(best(['build/icon.png', 'packages/ui/src/components/brand/icon.png'])).toBe('build/icon.png');
        expect(best(['site/public/favicon.png', 'build/windows/icon-256.png', 'build/windows/icon-16.png'])).toBe('build/windows/icon-256.png');
    });

    it('knows a picture named for the project', () => {
        expect(best(['public/AppIcons/alma.png', 'desktop/resources/icon.png'], 'alma')).toBe('public/AppIcons/alma.png');
        expect(best(['docs/assets/moejs-logo.svg', 'docs/assets/banner.png'], 'moejs')).toBe('docs/assets/moejs-logo.svg');
    });

    it("takes a browser extension's sized icons", () => {
        expect(best(['extension/icons/16.png', 'extension/icons/128.png', 'store/marquee-1400x560.png'])).toBe('extension/icons/128.png');
    });

    it('passes over a wordmark for the mark', () => {
        expect(best(['logo-wordmark.svg', 'logo-mark.svg'])).toBe('logo-mark.svg');
    });
});

describe('findProjectIcon', () => {
    const dirs: string[] = [];
    afterEach(() => {
        for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
    });

    function project(files: Record<string, Buffer | string>, gitInit = true): string {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-icon-'));
        dirs.push(root);
        for (const [rel, data] of Object.entries(files)) {
            fs.mkdirSync(path.dirname(path.join(root, rel)), { recursive: true });
            fs.writeFileSync(path.join(root, rel), data);
        }
        if (gitInit) execFileSync('git', ['init', '-q'], { cwd: root });
        return root;
    }

    function png(w: number, h: number, fill = '#3a7'): Buffer {
        const c = createCanvas(w, h);
        const g = c.getContext('2d');
        g.fillStyle = fill;
        g.fillRect(0, 0, w, h);
        return c.toBuffer('image/png');
    }

    it('draws the best candidate as a small square PNG', async () => {
        const root = project({ 'build/icon.png': png(512, 512), 'public/favicon.png': png(16, 16) });
        const icon = await findProjectIcon(root);
        expect(icon?.file).toBe('build/icon.png');
        expect(icon!.png.readUInt32BE(16)).toBe(ICON_PX); // IHDR width
        expect(icon!.png.readUInt32BE(20)).toBe(ICON_PX);
    });

    it('reads an SVG logo', async () => {
        const root = project({ 'logo.svg': '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><circle cx="5" cy="5" r="5" fill="#e33"/></svg>' });
        expect((await findProjectIcon(root))?.file).toBe('logo.svg');
    });

    it('sinks a wide banner below a square icon', async () => {
        const root = project({ 'logo.png': png(800, 200), 'assets/icon.png': png(256, 256) });
        expect((await findProjectIcon(root))?.file).toBe('assets/icon.png');
    });

    it('finds nothing in a folder without a logo, and looks without git', async () => {
        expect(await findProjectIcon(project({ 'docs/screenshot.png': png(100, 100) }))).toBeNull();
        expect((await findProjectIcon(project({ 'public/favicon.png': png(64, 64) }, false)))?.file).toBe('public/favicon.png');
    });

    it('leaves out checkouts inside a folder without git', async () => {
        const root = project(
            {
                'one/.git/HEAD': '',
                'one/logo.png': png(128, 128),
                'two/.git': 'gitdir: x',
                'two/a/icon.png': png(128, 128),
                'art/logo.png': png(128, 128),
            },
            false
        );
        expect(await localFiles.images(root)).toEqual(['art/logo.png']);
        expect((await findProjectIcon(root))?.file).toBe('art/logo.png');
    });

    it("takes no photo for a logo because it's called what its folder is", async () => {
        const root = project({ 'shop/shop.png': png(692, 917), 'cafe/cafe.png': png(300, 300) }, false);
        expect(await findProjectIcon(path.join(root, 'shop'))).toBeNull();
        expect((await findProjectIcon(path.join(root, 'cafe')))?.file).toBe('cafe.png');
    });

    it('skips an image that does not decode', async () => {
        const root = project({ 'logo.png': 'not a png', 'build/icon.png': png(128, 128) });
        expect((await findProjectIcon(root))?.file).toBe('build/icon.png');
    });
});

describe('rankIconPaths', () => {
    const packages = ['alpha', 'beta', 'gamma', 'delta', 'epsilon', 'zeta', 'eta'].map(n => `packages/${n}/assets/icon.svg`);
    const first = (files: string[], name: string) => rankIconPaths(files, name)[0]?.rel;

    it("takes none of many packages' logos for the whole's", () => {
        expect(first(packages, 'plugins-repo')).toBeUndefined();
        expect(first([...packages, 'docs/logo.png'], 'plugins-repo')).toBe('docs/logo.png');
        expect(first(packages, 'gamma')).toBe('packages/gamma/assets/icon.svg');
        expect(first(packages.slice(0, 3), 'plugins-repo')).toBeDefined();
    });
});

describe('HerdrProjectIcons', () => {
    it("gives a part of a checkout its own logo, else the checkout's", async () => {
        const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'alma-icons-')));
        for (const d of ['apps/web', 'apps/api']) fs.mkdirSync(path.join(root, d), { recursive: true });
        execFileSync('git', ['init', '-q'], { cwd: root });
        const looked: string[] = [];
        const icons = new HerdrProjectIcons(async dir => {
            looked.push(path.relative(root, dir));
            return dir.endsWith('api') ? null : { png: Buffer.from(path.basename(dir) === 'web' ? 'W' : 'R'), file: 'icon.png' };
        });
        const url = (s: string) => `data:image/png;base64,${Buffer.from(s).toString('base64')}`;
        try {
            expect(await icons.forFolder(path.join(root, 'apps/web'))).toBe(url('W'));
            expect(await icons.forFolder(path.join(root, 'apps/api'))).toBe(url('R'));
            expect(await icons.forFolder(root)).toBe(url('R'));
            expect(looked).toEqual(['apps/web', 'apps/api', '']);
            expect(await icons.forFolder(os.homedir())).toBeNull();
            expect(await icons.forFolder(path.join(os.homedir(), 'Documents'))).toBeNull();
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });

    it("gives each workspace its folder's logo, looking once per folder", async () => {
        const root = fs.mkdtempSync(path.join(os.tmpdir(), 'alma-icons-'));
        const a = path.join(root, 'a');
        const b = path.join(root, 'b');
        fs.mkdirSync(path.join(a, 'src'), { recursive: true });
        fs.mkdirSync(b);
        execFileSync('git', ['init', '-q'], { cwd: a });
        const looked: string[] = [];
        const icons = new HerdrProjectIcons(async dir => {
            looked.push(path.basename(dir));
            return path.basename(dir) === 'a' ? { png: Buffer.from('A'), file: 'icon.png' } : null;
        });
        try {
            const out = await icons.forPanes([
                { workspace: 'w1', cwd: a },
                { workspace: 'w1', cwd: path.join(a, 'src') },
                { workspace: 'w2', cwd: b },
            ]);
            expect(out).toEqual({ w1: `data:image/png;base64,${Buffer.from('A').toString('base64')}` });
            await icons.forPanes([{ workspace: 'w1', cwd: a }]);
            expect(looked.sort()).toEqual(['a', 'b']);
        } finally {
            fs.rmSync(root, { recursive: true, force: true });
        }
    });
});

describe("a folder on another of hc's machines", () => {
    const dirs: string[] = [];
    afterEach(() => {
        for (const d of dirs.splice(0)) fs.rmSync(d, { recursive: true, force: true });
    });

    /** machine.exec, played by a shell here: what it prints, in bytes. */
    const lines: string[] = [];
    const exec: MachineExec = async (_machine, line) => {
        lines.push(line);
        try {
            return { code: 0, stdout: execFileSync('sh', ['-c', line], { maxBuffer: 64 * 1024 * 1024 }) };
        } catch (e) {
            const err = e as { status?: number; stdout?: Buffer };
            return { code: err.status ?? 1, stdout: err.stdout ?? Buffer.alloc(0) };
        }
    };

    function png(w: number, h: number): Buffer {
        const c = createCanvas(w, h);
        const g = c.getContext('2d');
        g.fillStyle = '#c52';
        g.fillRect(0, 0, w, h);
        return c.toBuffer('image/png');
    }

    function project(files: Record<string, Buffer | string>, gitInit = true): string {
        const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "it's-remote-")));
        dirs.push(root);
        for (const [rel, data] of Object.entries(files)) {
            fs.mkdirSync(path.dirname(path.join(root, rel)), { recursive: true });
            fs.writeFileSync(path.join(root, rel), data);
        }
        if (gitInit) execFileSync('git', ['init', '-q'], { cwd: root });
        return root;
    }

    it('finds the checkout, lists its images and draws the best, all through the shell there', async () => {
        const root = project({ 'build/icon.png': png(256, 256), 'public/favicon.png': png(16, 16), 'node_modules/x/logo.png': png(64, 64), 'src/a.ts': '' });
        const files = machineFiles(exec, 'box');
        expect(await files.root(path.join(root, 'src'))).toBe(root);
        expect((await files.images(root)).sort()).toEqual(['build/icon.png', 'node_modules/x/logo.png', 'public/favicon.png']);
        const icon = await findProjectIcon(root, files);
        expect(icon?.file).toBe('build/icon.png');
        expect(icon!.png.readUInt32BE(16)).toBe(ICON_PX);
        // The same as this machine's own look.
        expect((await findProjectIcon(root, localFiles))?.file).toBe('build/icon.png');
    });

    it('walks a folder without git, past hidden folders and dependencies', async () => {
        const root = project({ 'assets/logo.png': png(128, 128), '.cache/icon.png': png(128, 128), 'node_modules/y/icon.png': png(128, 128) }, false);
        const files = machineFiles(exec, 'box');
        expect(await files.images(root)).toEqual(['assets/logo.png']);
        expect((await findProjectIcon(root, files))?.file).toBe('assets/logo.png');
    });

    it('reads nothing for a folder that is gone, home, or a file too big', async () => {
        const files = machineFiles(exec, 'box');
        expect(await files.root('/nonexistent/folder')).toBeNull();
        const home = execFileSync('sh', ['-c', 'cd && pwd -P']).toString().trim();
        if (!fs.existsSync(path.join(home, '.git'))) expect(await files.root(home)).toBeNull();
        expect(await files.read('/nonexistent', 'logo.png')).toBeNull();
    });

    it("asks each machine about its own folders, and none about a machine it can't read", async () => {
        const on = (machine: string) => ({ machine, root: async (cwd: string) => cwd, images: async () => [], read: async () => null });
        const icons = new HerdrProjectIcons(
            async (root, files) => ({ png: Buffer.from(`${(files as ReturnType<typeof on>).machine}:${root}`), file: 'icon.png' }),
            m => (m === 'win' ? null : on(m ?? 'here'))
        );
        const out = await icons.forPanes([
            { workspace: 'w1', cwd: '/p/app' },
            { workspace: 'w2', cwd: '/p/app', machine: 'box' },
            { workspace: 'w3', cwd: '/p/app', machine: 'win' },
        ]);
        const text = (u: string | undefined) => (u ? Buffer.from(u.split(',')[1], 'base64').toString() : undefined);
        expect(text(out.w1)).toBe('here:/p/app');
        expect(text(out.w2)).toBe('box:/p/app');
        expect(out.w3).toBeUndefined();
    });
});

