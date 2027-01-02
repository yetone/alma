import fs from 'node:fs';
import path from 'node:path';

/**
 * Drops from the Linux server package's node_modules what it never loads:
 * other systems' binaries, browser builds, sources and second copies, a
 * fifth of the download (X: @reatlat, GitHub: #1766). The desktop app's twin
 * is pruneNodeModules in desktop-native/cmd/almapack/stage.go.
 */
export function pruneServerModules(nodeModules: string, arch: 'x64' | 'arm64'): void {
    const at = (...parts: string[]) => path.join(nodeModules, ...parts);
    const drop = (...parts: string[]) => fs.rmSync(at(...parts), { recursive: true, force: true });
    const names = (...parts: string[]) => (fs.existsSync(at(...parts)) ? fs.readdirSync(at(...parts)) : []);

    // transformers' Node build never loads onnxruntime-web (its browser backend),
    // nor its own browser builds, wasm and source maps.
    drop('onnxruntime-web');
    const tfDist = ['@huggingface', 'transformers', 'dist'];
    for (const file of names(...tfDist)) {
        if (!file.startsWith('transformers.node.') || file.endsWith('.map')) drop(...tfDist, file);
    }

    // onnxruntime-node ships every platform's binaries (bin/napi-v3/<platform>/<arch>); keep this one's,
    // and its library once: the addon asks for libonnxruntime.so.1, npm also unpacks it as .so.1.21.0.
    const ort = ['onnxruntime-node', 'bin', 'napi-v3'];
    for (const platform of names(...ort)) {
        for (const cpu of names(...ort, platform)) {
            if (platform !== 'linux' || cpu !== arch) drop(...ort, platform, cpu);
        }
    }
    const libs = names(...ort, 'linux', arch);
    if (libs.includes('libonnxruntime.so.1')) {
        for (const file of libs) if (/^libonnxruntime\.so\.\d+\.[\d.]+$/.test(file)) drop(...ort, 'linux', arch, file);
    }

    // node-pty: its addon for Linux is the one npm built here; the prebuilt
    // ones are for macOS and Windows, the rest is what they are built from.
    for (const target of names('node-pty', 'prebuilds')) {
        if (!target.startsWith('linux-') || !target.includes(arch)) drop('node-pty', 'prebuilds', target);
    }
    drop('node-pty', 'deps');
    drop('node-pty', 'third_party');

    // better-sqlite3 loads build/Release/better_sqlite3.node only.
    drop('better-sqlite3', 'deps');
    drop('better-sqlite3', 'src');

    // jieba-wasm is the same 4 MB four times; Node loads pkg/nodejs.
    if (names('jieba-wasm', 'pkg').includes('nodejs')) {
        for (const build of names('jieba-wasm', 'pkg')) if (build !== 'nodejs') drop('jieba-wasm', 'pkg', build);
    }
}
