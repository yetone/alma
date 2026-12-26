const B64_ALPHABET: string = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';

export function utf8Encode(s: string): Uint8Array {
  const out: number[] = [];
  let i = 0;
  while (i < s.length) {
    let cp = s.charCodeAt(i);
    i++;
    if (cp >= 0xD800 && cp <= 0xDBFF) {
      if (i < s.length) {
        const low = s.charCodeAt(i);
        if (low >= 0xDC00 && low <= 0xDFFF) {
          cp = 0x10000 + ((cp - 0xD800) << 10) + (low - 0xDC00);
          i++;
        } else {
          cp = 0xFFFD;
        }
      } else {
        cp = 0xFFFD;
      }
    } else if (cp >= 0xDC00 && cp <= 0xDFFF) {
      cp = 0xFFFD;
    }
    if (cp < 0x80) {
      out.push(cp);
    } else if (cp < 0x800) {
      out.push(0xC0 | (cp >> 6));
      out.push(0x80 | (cp & 0x3F));
    } else if (cp < 0x10000) {
      out.push(0xE0 | (cp >> 12));
      out.push(0x80 | ((cp >> 6) & 0x3F));
      out.push(0x80 | (cp & 0x3F));
    } else {
      out.push(0xF0 | (cp >> 18));
      out.push(0x80 | ((cp >> 12) & 0x3F));
      out.push(0x80 | ((cp >> 6) & 0x3F));
      out.push(0x80 | (cp & 0x3F));
    }
  }
  return new Uint8Array(out);
}

export function utf8Decode(b: Uint8Array): string {
  let out = '';
  let i = 0;
  while (i < b.length) {
    const c = b[i];
    if (c < 0x80) {
      out += String.fromCharCode(c);
      i++;
    } else if (c >= 0xC0 && c < 0xE0 && i + 1 < b.length) {
      const c1 = b[i + 1];
      out += String.fromCharCode(((c & 0x1F) << 6) | (c1 & 0x3F));
      i += 2;
    } else if (c >= 0xE0 && c < 0xF0 && i + 2 < b.length) {
      const c1 = b[i + 1];
      const c2 = b[i + 2];
      out += String.fromCharCode(((c & 0x0F) << 12) | ((c1 & 0x3F) << 6) | (c2 & 0x3F));
      i += 3;
    } else if (c >= 0xF0 && c < 0xF8 && i + 3 < b.length) {
      const c1 = b[i + 1];
      const c2 = b[i + 2];
      const c3 = b[i + 3];
      let cp = ((c & 0x07) << 18) | ((c1 & 0x3F) << 12) | ((c2 & 0x3F) << 6) | (c3 & 0x3F);
      cp -= 0x10000;
      out += String.fromCharCode(0xD800 + (cp >> 10), 0xDC00 + (cp & 0x3FF));
      i += 4;
    } else {
      out += '\uFFFD';
      i++;
    }
  }
  return out;
}

export function concatBytes(parts: Uint8Array[]): Uint8Array {
  let total = 0;
  for (const p of parts) {
    total += p.length;
  }
  const out = new Uint8Array(total);
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.length;
  }
  return out;
}

export function subBytes(b: Uint8Array, start: number, end: number): Uint8Array {
  const s = Math.max(0, start);
  const e = Math.min(b.length, end);
  if (e <= s) {
    return new Uint8Array(0);
  }
  const out = new Uint8Array(e - s);
  for (let i = s; i < e; i++) {
    out[i - s] = b[i];
  }
  return out;
}

export function copyBytes(b: Uint8Array): Uint8Array {
  const out = new Uint8Array(b.length);
  out.set(b);
  return out;
}

export function base64Encode(data: Uint8Array): string {
  let out = '';
  let i = 0;
  while (i < data.length) {
    const b0 = data[i];
    const has1 = i + 1 < data.length;
    const has2 = i + 2 < data.length;
    const b1 = has1 ? data[i + 1] : 0;
    const b2 = has2 ? data[i + 2] : 0;
    out += B64_ALPHABET.charAt(b0 >> 2);
    out += B64_ALPHABET.charAt(((b0 & 3) << 4) | (b1 >> 4));
    if (has1) {
      out += B64_ALPHABET.charAt(((b1 & 15) << 2) | (b2 >> 6));
    } else {
      out += '=';
    }
    if (has2) {
      out += B64_ALPHABET.charAt(b2 & 63);
    } else {
      out += '=';
    }
    i += 3;
  }
  return out;
}

export function base64UrlEncode(data: Uint8Array): string {
  let s = base64Encode(data);
  s = s.replace(/\+/g, '-').replace(/\//g, '_');
  while (s.endsWith('=')) {
    s = s.substring(0, s.length - 1);
  }
  return s;
}

function b64Value(code: number): number {
  if (code >= 65 && code <= 90) {
    return code - 65;
  }
  if (code >= 97 && code <= 122) {
    return code - 71;
  }
  if (code >= 48 && code <= 57) {
    return code + 4;
  }
  if (code === 43 || code === 45) {
    return 62;
  }
  if (code === 47 || code === 95) {
    return 63;
  }
  return -1;
}

export function base64UrlDecode(text: string): Uint8Array | null {
  let s = text.replace(/-/g, '+').replace(/_/g, '/');
  while (s.endsWith('=')) {
    s = s.substring(0, s.length - 1);
  }
  const rem = s.length % 4;
  if (rem === 1) {
    return null;
  }
  if (rem === 2) {
    s += '==';
  } else if (rem === 3) {
    s += '=';
  }
  const out: number[] = [];
  let i = 0;
  while (i < s.length) {
    const c0 = b64Value(s.charCodeAt(i));
    const c1 = b64Value(s.charCodeAt(i + 1));
    const c2raw = s.charAt(i + 2);
    const c3raw = s.charAt(i + 3);
    const c2 = c2raw === '=' ? 0 : b64Value(c2raw.charCodeAt(0));
    const c3 = c3raw === '=' ? 0 : b64Value(c3raw.charCodeAt(0));
    if (c0 < 0 || c1 < 0 || c2 < 0 || c3 < 0) {
      return null;
    }
    out.push((c0 << 2) | (c1 >> 4));
    if (c2raw !== '=') {
      out.push(((c1 & 15) << 4) | (c2 >> 2));
    }
    if (c3raw !== '=') {
      out.push(((c2 & 3) << 6) | c3);
    }
    i += 4;
  }
  return new Uint8Array(out);
}

export function hexEncode(data: Uint8Array): string {
  let out = '';
  for (let i = 0; i < data.length; i++) {
    const h = data[i].toString(16);
    out += h.length === 1 ? '0' + h : h;
  }
  return out;
}

export function timingSafeEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) {
    return false;
  }
  let diff = 0;
  for (let i = 0; i < a.length; i++) {
    diff |= a[i] ^ b[i];
  }
  return diff === 0;
}

const SHA256_K: number[] = [
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2
];

function rotr(x: number, n: number): number {
  return ((x >>> n) | (x << (32 - n))) >>> 0;
}

export function sha256(data: Uint8Array): Uint8Array {
  const total = (((data.length + 9 + 63) >> 6) << 6);
  const buf = new Uint8Array(total);
  buf.set(data);
  buf[data.length] = 0x80;
  const highBits = Math.floor(data.length / 536870912);
  const lowBits = (data.length << 3) >>> 0;
  buf[total - 8] = (highBits >>> 24) & 0xFF;
  buf[total - 7] = (highBits >>> 16) & 0xFF;
  buf[total - 6] = (highBits >>> 8) & 0xFF;
  buf[total - 5] = highBits & 0xFF;
  buf[total - 4] = (lowBits >>> 24) & 0xFF;
  buf[total - 3] = (lowBits >>> 16) & 0xFF;
  buf[total - 2] = (lowBits >>> 8) & 0xFF;
  buf[total - 1] = lowBits & 0xFF;

  let h0 = 0x6a09e667;
  let h1 = 0xbb67ae85;
  let h2 = 0x3c6ef372;
  let h3 = 0xa54ff53a;
  let h4 = 0x510e527f;
  let h5 = 0x9b05688c;
  let h6 = 0x1f83d9ab;
  let h7 = 0x5be0cd19;
  const w = new Uint32Array(64);
  for (let off = 0; off < total; off += 64) {
    for (let i = 0; i < 16; i++) {
      const p = off + i * 4;
      w[i] = ((buf[p] << 24) | (buf[p + 1] << 16) | (buf[p + 2] << 8) | buf[p + 3]) >>> 0;
    }
    for (let i = 16; i < 64; i++) {
      const s0 = (rotr(w[i - 15], 7) ^ rotr(w[i - 15], 18) ^ (w[i - 15] >>> 3)) >>> 0;
      const s1 = (rotr(w[i - 2], 17) ^ rotr(w[i - 2], 19) ^ (w[i - 2] >>> 10)) >>> 0;
      w[i] = (w[i - 16] + s0 + w[i - 7] + s1) >>> 0;
    }
    let a = h0;
    let b = h1;
    let c = h2;
    let d = h3;
    let e = h4;
    let f = h5;
    let g = h6;
    let h = h7;
    for (let i = 0; i < 64; i++) {
      const S1 = (rotr(e, 6) ^ rotr(e, 11) ^ rotr(e, 25)) >>> 0;
      const ch = ((e & f) ^ (~e & g)) >>> 0;
      const temp1 = (h + S1 + ch + SHA256_K[i] + w[i]) >>> 0;
      const S0 = (rotr(a, 2) ^ rotr(a, 13) ^ rotr(a, 22)) >>> 0;
      const maj = ((a & b) ^ (a & c) ^ (b & c)) >>> 0;
      const temp2 = (S0 + maj) >>> 0;
      h = g;
      g = f;
      f = e;
      e = (d + temp1) >>> 0;
      d = c;
      c = b;
      b = a;
      a = (temp1 + temp2) >>> 0;
    }
    h0 = (h0 + a) >>> 0;
    h1 = (h1 + b) >>> 0;
    h2 = (h2 + c) >>> 0;
    h3 = (h3 + d) >>> 0;
    h4 = (h4 + e) >>> 0;
    h5 = (h5 + f) >>> 0;
    h6 = (h6 + g) >>> 0;
    h7 = (h7 + h) >>> 0;
  }
  const out = new Uint8Array(32);
  const hs: number[] = [h0, h1, h2, h3, h4, h5, h6, h7];
  for (let i = 0; i < 8; i++) {
    out[i * 4] = (hs[i] >>> 24) & 0xFF;
    out[i * 4 + 1] = (hs[i] >>> 16) & 0xFF;
    out[i * 4 + 2] = (hs[i] >>> 8) & 0xFF;
    out[i * 4 + 3] = hs[i] & 0xFF;
  }
  return out;
}

export function hmacSha256(key: Uint8Array, msg: Uint8Array): Uint8Array {
  const block = new Uint8Array(64);
  if (key.length > 64) {
    block.set(sha256(key));
  } else {
    block.set(key);
  }
  const inner = new Uint8Array(64 + msg.length);
  const outer = new Uint8Array(64 + 32);
  for (let i = 0; i < 64; i++) {
    inner[i] = block[i] ^ 0x36;
    outer[i] = block[i] ^ 0x5c;
  }
  inner.set(msg, 64);
  const innerHash = sha256(inner);
  outer.set(innerHash, 64);
  return sha256(outer);
}

export function hkdfSha256(ikm: Uint8Array, salt: Uint8Array, info: Uint8Array, len: number): Uint8Array {
  const prk = hmacSha256(salt, ikm);
  const out = new Uint8Array(len);
  let prev = new Uint8Array(0);
  let at = 0;
  let counter = 1;
  while (at < len) {
    const parts: Uint8Array[] = [prev, info, new Uint8Array([counter])];
    prev = hmacSha256(prk, concatBytes(parts));
    let take = prev.length;
    if (at + take > len) {
      take = len - at;
    }
    for (let i = 0; i < take; i++) {
      out[at + i] = prev[i];
    }
    at += take;
    counter++;
  }
  return out;
}

export function parseIsoOr(s: string | null): number {
  if (s === null) {
    return NaN;
  }
  const re = new RegExp('^(\\d{4})-(\\d{2})-(\\d{2})[T ](\\d{2}):(\\d{2}):(\\d{2})(?:\\.(\\d+))?(Z|[+-]\\d{2}:?\\d{2})?$');
  const m = re.exec(s.trim());
  if (m === null) {
    return NaN;
  }
  const y = Number(m[1]);
  const mo = Number(m[2]);
  const d = Number(m[3]);
  const hh = Number(m[4]);
  const mm = Number(m[5]);
  const ss = Number(m[6]);
  let ms = 0;
  if (m[7] !== undefined && m[7].length > 0) {
    let frac = m[7];
    while (frac.length < 3) {
      frac += '0';
    }
    ms = Number(frac.substring(0, 3));
  }
  let t = Date.UTC(y, mo - 1, d, hh, mm, ss, ms);
  const tz = m[8];
  if (tz !== undefined && tz.length > 0 && tz !== 'Z' && tz !== 'z') {
    const sign = tz.charAt(0) === '-' ? -1 : 1;
    const body = tz.substring(1).replace(':', '');
    const oh = Number(body.substring(0, 2));
    const om = Number(body.substring(2, 4));
    t -= sign * (oh * 60 + om) * 60000;
  }
  return t;
}

export function sleep(ms: number): Promise<void> {
  return new Promise<void>((resolve) => {
    setTimeout(() => {
      resolve();
    }, ms);
  });
}

export function randomUuid(): string {
  let out = '';
  for (let i = 0; i < 36; i++) {
    if (i === 8 || i === 13 || i === 18 || i === 23) {
      out += '-';
    } else if (i === 14) {
      out += '4';
    } else if (i === 19) {
      out += '8';
    } else {
      const r = Math.floor(Math.random() * 16);
      out += r.toString(16);
    }
  }
  return out;
}
