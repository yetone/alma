/**
 * [INPUT]: 从标准输入读取语言包清单和单声道 WAV。
 * [OUTPUT]: 逐行返回转写结果或加载错误。
 * [POS]: 只在桌面子进程内加载一份 TinyASR 模型。
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { createHash } = require('node:crypto');
const { gunzipSync } = require('node:zlib');
const { createInterface } = require('node:readline');

function read(dir, asset) {
    const bytes = readFileSync(join(dir, asset.name));
    if (createHash('sha256').update(bytes).digest('hex') !== asset.sha256) {
        throw new Error('TinyASR: checksum mismatch for ' + asset.name);
    }
    return bytes;
}

function load({ dir, files: [runtime, vad, model] }) {
    const module = new WebAssembly.Module(read(dir, runtime));
    const x = new WebAssembly.Instance(module, { env: { now: () => performance.now() / 1000 } }).exports;
    // 分配内存可使原有视图失效。每次读取都重新取视图。
    function string(p) {
        const mem = Buffer.from(x.memory.buffer);
        return mem.toString('utf8', p, mem.indexOf(0, p));
    }
    function put(bytes) {
        const p = x.tinyasr_alloc(bytes.length);
        new Uint8Array(x.memory.buffer, p, bytes.length).set(bytes);
        return [p, bytes.length];
    }
    const error = put(Buffer.alloc(512));
    const weights = put(gunzipSync(read(dir, model)));
    const silence = put(gunzipSync(read(dir, vad)));
    const handle = x.tinyasr_load(...weights, ...silence, ...error);
    x.tinyasr_dealloc(...weights);
    x.tinyasr_dealloc(...silence);
    if (!handle) throw new Error(string(error[0]));

    const samples = 5 * 16000;
    const pcm = x.tinyasr_alloc(samples * 4);
    return function transcribe(wav, language) {
        const lang = put(Buffer.from(language + '\0'));
        const file = x.tinyasr_file_new(handle, lang[0], 4, ...error);
        x.tinyasr_dealloc(...lang);
        if (!file) throw new Error(string(error[0]));
        let text = '';
        function drain() {
            for (let p; (p = x.tinyasr_file_next(file));) {
                for (const word of JSON.parse(string(p))) {
                    if (text && !word.join && !text.endsWith('\n') && !word.text.startsWith('\n')) text += ' ';
                    text += word.text;
                }
            }
        }
        try {
            const bytes = Buffer.from(wav, 'base64');
            for (let pos = 44; pos < bytes.length; pos += samples * 2) {
                const n = Math.min(samples, (bytes.length - pos) / 2);
                const out = new Float32Array(x.memory.buffer, pcm, n);
                for (let i = 0; i < n; i++) out[i] = bytes.readInt16LE(pos + 2 * i) / 32768;
                x.tinyasr_file_push(file, pcm, n);
                drain();
            }
            x.tinyasr_file_finish(file);
            drain();
            return text.trim();
        } finally {
            x.tinyasr_file_free(file);
        }
    }
}

let loaded, transcribe;
createInterface({ input: process.stdin }).on('line', line => {
    const request = JSON.parse(line);
    const reply = result => process.stdout.write('@@alma-whisper ' + JSON.stringify({ id: request.id, ...result }) + '\n');
    try {
        const key = request.files[2].sha256;
        if (loaded !== key) {
            loaded = transcribe = undefined;
            transcribe = load(request);
            loaded = key;
        }
        const value = request.type === 'init' ? null : transcribe(request.wav, request.language);
        reply({ ok: true, value });
    } catch (error) {
        loaded = transcribe = undefined;
        reply({ ok: false, error: error.message });
    }
});
