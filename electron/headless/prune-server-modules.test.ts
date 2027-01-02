import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { expect, it } from 'vitest';
import { pruneServerModules } from '../../scripts/prune-server-modules';

it('leaves the Linux server package what it loads, once', () => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'prune-'));
    const keep = [
        '@huggingface/transformers/dist/transformers.node.mjs',
        'better-sqlite3/build/Release/better_sqlite3.node',
        'better-sqlite3/lib/index.js',
        'jieba-wasm/pkg/nodejs/jieba_rs_wasm.js',
        'node-pty/build/Release/pty.node',
        'node-pty/lib/index.js',
        'onnxruntime-node/bin/napi-v3/linux/x64/libonnxruntime.so.1',
        'onnxruntime-node/bin/napi-v3/linux/x64/libonnxruntime_providers_shared.so',
        'onnxruntime-node/bin/napi-v3/linux/x64/onnxruntime_binding.node',
    ];
    const gone = [
        '@huggingface/transformers/dist/transformers.node.mjs.map',
        '@huggingface/transformers/dist/transformers.web.js',
        'better-sqlite3/deps/sqlite3/sqlite3.c',
        'better-sqlite3/src/better_sqlite3.cpp',
        'jieba-wasm/pkg/web/jieba_rs_wasm.js',
        'node-pty/deps/winpty/x.cc',
        'node-pty/prebuilds/darwin-arm64/pty.node',
        'node-pty/prebuilds/win32-x64/pty.pdb',
        'node-pty/third_party/conpty/conpty.dll',
        'onnxruntime-node/bin/napi-v3/linux/arm64/onnxruntime_binding.node',
        'onnxruntime-node/bin/napi-v3/linux/x64/libonnxruntime.so.1.21.0',
        'onnxruntime-node/bin/napi-v3/win32/x64/onnxruntime.dll',
        'onnxruntime-web/dist/ort.wasm',
    ];
    try {
        for (const file of [...keep, ...gone]) {
            fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
            fs.writeFileSync(path.join(dir, file), 'x');
        }
        pruneServerModules(dir, 'x64');
        const left = fs.readdirSync(dir, { recursive: true, withFileTypes: true }).filter(e => e.isFile());
        expect(left.map(e => path.relative(dir, path.join(e.parentPath, e.name)).split(path.sep).join('/')).sort()).toEqual(keep);
    } finally {
        fs.rmSync(dir, { recursive: true, force: true });
    }
});
