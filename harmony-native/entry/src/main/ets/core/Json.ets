import { utf8Decode } from './Bytes';

export class J {
  static readonly NULL: number = 0;
  static readonly BOOL: number = 1;
  static readonly NUM: number = 2;
  static readonly STR: number = 3;
  static readonly ARR: number = 4;
  static readonly OBJ: number = 5;
  static readonly BYTES: number = 6;

  kind: number = 0;
  b: boolean = false;
  n: number = 0;
  s: string = '';
  a: J[] = [];
  o: Map<string, J> = new Map<string, J>();
  bytes: Uint8Array = new Uint8Array(0);

  constructor(kind: number) {
    this.kind = kind;
  }

  static vNull(): J {
    return new J(J.NULL);
  }

  static vBool(v: boolean): J {
    const j = new J(J.BOOL);
    j.b = v;
    return j;
  }

  static vNum(v: number): J {
    const j = new J(J.NUM);
    j.n = v;
    return j;
  }

  static vStr(v: string): J {
    const j = new J(J.STR);
    j.s = v;
    return j;
  }

  static vArr(items?: J[]): J {
    const j = new J(J.ARR);
    if (items !== undefined) {
      for (const it of items) {
        j.a.push(it);
      }
    }
    return j;
  }

  static vObj(map?: Map<string, J>): J {
    const j = new J(J.OBJ);
    if (map !== undefined) {
      map.forEach((v: J, k: string) => {
        j.o.set(k, v);
      });
    }
    return j;
  }

  static vBytes(data: Uint8Array): J {
    const j = new J(J.BYTES);
    j.bytes = data;
    return j;
  }

  static parse(text: string): J | null {
    const p = new JsonParser(text);
    const v = p.parseValue();
    if (v === null) {
      return null;
    }
    p.skipWs();
    if (p.i < text.length) {
      return null;
    }
    return v;
  }

  static parseBytes(data: Uint8Array): J | null {
    return J.parse(utf8Decode(data));
  }

  isNull(): boolean {
    return this.kind === J.NULL;
  }

  isObj(): boolean {
    return this.kind === J.OBJ;
  }

  isArr(): boolean {
    return this.kind === J.ARR;
  }

  isStr(): boolean {
    return this.kind === J.STR;
  }

  isNum(): boolean {
    return this.kind === J.NUM;
  }

  isBytes(): boolean {
    return this.kind === J.BYTES;
  }

  asString(): string | null {
    return this.kind === J.STR ? this.s : null;
  }

  asNum(): number | null {
    return this.kind === J.NUM ? this.n : null;
  }

  asInt(): number | null {
    if (this.kind !== J.NUM) {
      return null;
    }
    return Math.trunc(this.n);
  }

  asBool(): boolean | null {
    if (this.kind === J.BOOL) {
      return this.b;
    }
    if (this.kind === J.NUM) {
      return this.n !== 0;
    }
    if (this.kind === J.STR) {
      return this.s === 'true';
    }
    return null;
  }

  asArray(): J[] | null {
    return this.kind === J.ARR ? this.a : null;
  }

  asObject(): Map<string, J> | null {
    return this.kind === J.OBJ ? this.o : null;
  }

  asBytes(): Uint8Array | null {
    return this.kind === J.BYTES ? this.bytes : null;
  }

  get(key: string): J | null {
    if (this.kind !== J.OBJ) {
      return null;
    }
    const v = this.o.get(key);
    return v === undefined ? null : v;
  }

  at(i: number): J | null {
    if (this.kind !== J.ARR || i < 0 || i >= this.a.length) {
      return null;
    }
    return this.a[i];
  }

  has(key: string): boolean {
    return this.kind === J.OBJ && this.o.has(key);
  }

  str(key: string): string | null {
    const v = this.get(key);
    return v === null ? null : v.asString();
  }

  num(key: string): number | null {
    const v = this.get(key);
    return v === null ? null : v.asNum();
  }

  int(key: string): number | null {
    const v = this.get(key);
    return v === null ? null : v.asInt();
  }

  bool(key: string): boolean | null {
    const v = this.get(key);
    return v === null ? null : v.asBool();
  }

  arr(key: string): J[] | null {
    const v = this.get(key);
    return v === null ? null : v.asArray();
  }

  obj(key: string): Map<string, J> | null {
    const v = this.get(key);
    return v === null ? null : v.asObject();
  }

  bytesOf(key: string): Uint8Array | null {
    const v = this.get(key);
    return v === null ? null : v.asBytes();
  }

  set(key: string, v: J): void {
    if (this.kind === J.OBJ) {
      this.o.set(key, v);
    }
  }

  truthy(): boolean {
    if (this.kind === J.NULL) {
      return false;
    }
    if (this.kind === J.BOOL) {
      return this.b;
    }
    if (this.kind === J.NUM) {
      return this.n !== 0 && !isNaN(this.n);
    }
    if (this.kind === J.STR) {
      return this.s.length > 0;
    }
    return true;
  }

  clone(): J {
    const out = new J(this.kind);
    out.b = this.b;
    out.n = this.n;
    out.s = this.s;
    out.bytes = this.bytes;
    if (this.kind === J.ARR) {
      for (const it of this.a) {
        out.a.push(it.clone());
      }
    } else if (this.kind === J.OBJ) {
      this.o.forEach((v: J, k: string) => {
        out.o.set(k, v.clone());
      });
    }
    return out;
  }

  saying(flags: Set<string>): J {
    if (this.kind !== J.OBJ) {
      return this.clone();
    }
    const out = new Map<string, J>();
    let kept = 0;
    this.o.forEach((v: J, k: string) => {
      let says = true;
      if (v.kind === J.NULL) {
        says = false;
      } else if (v.kind === J.BOOL) {
        says = v.b || !flags.has(k);
      } else if (v.kind === J.ARR) {
        says = v.a.length > 0;
      } else if (v.kind === J.OBJ) {
        says = v.o.size > 0;
      }
      if (says) {
        out.set(k, v.clone());
        kept++;
      }
    });
    if (out.size === this.o.size) {
      return this.clone();
    }
    return J.vObj(out);
  }

  merging(other: J): J {
    if (this.kind === J.OBJ && other.kind === J.OBJ) {
      const out = new Map<string, J>();
      this.o.forEach((v: J, k: string) => {
        out.set(k, v.clone());
      });
      other.o.forEach((v: J, k: string) => {
        out.set(k, v.clone());
      });
      return J.vObj(out);
    }
    return other.clone();
  }

  without(keys: string[]): J {
    if (this.kind !== J.OBJ) {
      return this.clone();
    }
    const out = new Map<string, J>();
    this.o.forEach((v: J, k: string) => {
      if (!keys.includes(k)) {
        out.set(k, v.clone());
      }
    });
    return J.vObj(out);
  }

  text(): string {
    const out: string[] = [];
    this.write(out);
    return out.join('');
  }

  private write(out: string[]): void {
    if (this.kind === J.NULL) {
      out.push('null');
    } else if (this.kind === J.BOOL) {
      out.push(this.b ? 'true' : 'false');
    } else if (this.kind === J.NUM) {
      if (isNaN(this.n) || !isFinite(this.n)) {
        out.push('null');
      } else if (Math.floor(this.n) === this.n && Math.abs(this.n) < 1e15) {
        out.push(this.n.toFixed(0));
      } else {
        out.push(String(this.n));
      }
    } else if (this.kind === J.STR) {
      out.push(J.quote(this.s));
    } else if (this.kind === J.ARR) {
      out.push('[');
      for (let i = 0; i < this.a.length; i++) {
        if (i > 0) {
          out.push(',');
        }
        this.a[i].write(out);
      }
      out.push(']');
    } else if (this.kind === J.OBJ) {
      out.push('{');
      let first = true;
      this.o.forEach((v: J, k: string) => {
        if (!first) {
          out.push(',');
        }
        first = false;
        out.push(J.quote(k));
        out.push(':');
        v.write(out);
      });
      out.push('}');
    } else if (this.kind === J.BYTES) {
      out.push('null');
    }
  }

  static quote(s: string): string {
    let out = '"';
    for (let i = 0; i < s.length; i++) {
      const c = s.charCodeAt(i);
      if (c === 34) {
        out += '\\"';
      } else if (c === 92) {
        out += '\\\\';
      } else if (c === 10) {
        out += '\\n';
      } else if (c === 13) {
        out += '\\r';
      } else if (c === 9) {
        out += '\\t';
      } else if (c === 8) {
        out += '\\b';
      } else if (c === 12) {
        out += '\\f';
      } else if (c < 32) {
        let h = c.toString(16);
        while (h.length < 4) {
          h = '0' + h;
        }
        out += '\\u' + h;
      } else {
        out += s.charAt(i);
      }
    }
    return out + '"';
  }
}

class JsonParser {
  text: string = '';
  i: number = 0;
  bad: boolean = false;

  constructor(text: string) {
    this.text = text;
  }

  skipWs(): void {
    while (this.i < this.text.length) {
      const c = this.text.charCodeAt(this.i);
      if (c === 32 || c === 10 || c === 13 || c === 9) {
        this.i++;
      } else {
        break;
      }
    }
  }

  parseValue(): J | null {
    if (this.bad) {
      return null;
    }
    this.skipWs();
    if (this.i >= this.text.length) {
      this.bad = true;
      return null;
    }
    const c = this.text.charAt(this.i);
    if (c === '{') {
      return this.parseObject();
    }
    if (c === '[') {
      return this.parseArray();
    }
    if (c === '"') {
      const s = this.parseString();
      return s === null ? null : J.vStr(s);
    }
    if (c === 't') {
      if (this.text.substring(this.i, this.i + 4) === 'true') {
        this.i += 4;
        return J.vBool(true);
      }
      this.bad = true;
      return null;
    }
    if (c === 'f') {
      if (this.text.substring(this.i, this.i + 5) === 'false') {
        this.i += 5;
        return J.vBool(false);
      }
      this.bad = true;
      return null;
    }
    if (c === 'n') {
      if (this.text.substring(this.i, this.i + 4) === 'null') {
        this.i += 4;
        return J.vNull();
      }
      this.bad = true;
      return null;
    }
    if (c === '-' || (c >= '0' && c <= '9')) {
      return this.parseNumber();
    }
    this.bad = true;
    return null;
  }

  parseNumber(): J | null {
    const start = this.i;
    if (this.text.charAt(this.i) === '-') {
      this.i++;
    }
    if (this.i >= this.text.length) {
      this.bad = true;
      return null;
    }
    let c = this.text.charAt(this.i);
    if (c === '0') {
      this.i++;
    } else if (c >= '1' && c <= '9') {
      while (this.i < this.text.length) {
        c = this.text.charAt(this.i);
        if (c >= '0' && c <= '9') {
          this.i++;
        } else {
          break;
        }
      }
    } else {
      this.bad = true;
      return null;
    }
    if (this.i < this.text.length && this.text.charAt(this.i) === '.') {
      this.i++;
      let digits = 0;
      while (this.i < this.text.length) {
        c = this.text.charAt(this.i);
        if (c >= '0' && c <= '9') {
          this.i++;
          digits++;
        } else {
          break;
        }
      }
      if (digits === 0) {
        this.bad = true;
        return null;
      }
    }
    if (this.i < this.text.length) {
      c = this.text.charAt(this.i);
      if (c === 'e' || c === 'E') {
        this.i++;
        if (this.i < this.text.length) {
          c = this.text.charAt(this.i);
          if (c === '+' || c === '-') {
            this.i++;
          }
        }
        let digits = 0;
        while (this.i < this.text.length) {
          c = this.text.charAt(this.i);
          if (c >= '0' && c <= '9') {
            this.i++;
            digits++;
          } else {
            break;
          }
        }
        if (digits === 0) {
          this.bad = true;
          return null;
        }
      }
    }
    const n = Number(this.text.substring(start, this.i));
    if (isNaN(n)) {
      this.bad = true;
      return null;
    }
    return J.vNum(n);
  }

  parseString(): string | null {
    if (this.text.charAt(this.i) !== '"') {
      this.bad = true;
      return null;
    }
    this.i++;
    let out = '';
    while (this.i < this.text.length) {
      const c = this.text.charAt(this.i);
      if (c === '"') {
        this.i++;
        return out;
      }
      if (c === '\\') {
        this.i++;
        if (this.i >= this.text.length) {
          this.bad = true;
          return null;
        }
        const e = this.text.charAt(this.i);
        this.i++;
        if (e === '"') {
          out += '"';
        } else if (e === '\\') {
          out += '\\';
        } else if (e === '/') {
          out += '/';
        } else if (e === 'b') {
          out += '\b';
        } else if (e === 'f') {
          out += '\f';
        } else if (e === 'n') {
          out += '\n';
        } else if (e === 'r') {
          out += '\r';
        } else if (e === 't') {
          out += '\t';
        } else if (e === 'u') {
          const u = this.readHex4();
          if (u < 0) {
            this.bad = true;
            return null;
          }
          if (u >= 0xD800 && u <= 0xDBFF) {
            if (this.i + 1 < this.text.length && this.text.charAt(this.i) === '\\' && this.text.charAt(this.i + 1) === 'u') {
              const save = this.i;
              this.i += 2;
              const low = this.readHex4();
              if (low >= 0xDC00 && low <= 0xDFFF) {
                out += String.fromCharCode(u, low);
              } else {
                this.i = save;
                out += '\uFFFD';
              }
            } else {
              out += '\uFFFD';
            }
          } else if (u >= 0xDC00 && u <= 0xDFFF) {
            out += '\uFFFD';
          } else {
            out += String.fromCharCode(u);
          }
        } else {
          this.bad = true;
          return null;
        }
        continue;
      }
      const code = this.text.charCodeAt(this.i);
      if (code < 0x20) {
        this.bad = true;
        return null;
      }
      out += c;
      this.i++;
    }
    this.bad = true;
    return null;
  }

  readHex4(): number {
    if (this.i + 4 > this.text.length) {
      return -1;
    }
    let v = 0;
    for (let k = 0; k < 4; k++) {
      const h = hexVal(this.text.charCodeAt(this.i + k));
      if (h < 0) {
        return -1;
      }
      v = (v << 4) | h;
    }
    this.i += 4;
    return v;
  }

  parseArray(): J | null {
    this.i++;
    const arr: J[] = [];
    this.skipWs();
    if (this.i < this.text.length && this.text.charAt(this.i) === ']') {
      this.i++;
      return J.vArr(arr);
    }
    while (true) {
      const v = this.parseValue();
      if (v === null || this.bad) {
        return null;
      }
      arr.push(v);
      this.skipWs();
      if (this.i >= this.text.length) {
        this.bad = true;
        return null;
      }
      const c = this.text.charAt(this.i);
      if (c === ',') {
        this.i++;
        continue;
      }
      if (c === ']') {
        this.i++;
        return J.vArr(arr);
      }
      this.bad = true;
      return null;
    }
  }

  parseObject(): J | null {
    this.i++;
    const map = new Map<string, J>();
    this.skipWs();
    if (this.i < this.text.length && this.text.charAt(this.i) === '}') {
      this.i++;
      return J.vObj(map);
    }
    while (true) {
      this.skipWs();
      if (this.i >= this.text.length || this.text.charAt(this.i) !== '"') {
        this.bad = true;
        return null;
      }
      const key = this.parseString();
      if (key === null) {
        return null;
      }
      this.skipWs();
      if (this.i >= this.text.length || this.text.charAt(this.i) !== ':') {
        this.bad = true;
        return null;
      }
      this.i++;
      const v = this.parseValue();
      if (v === null || this.bad) {
        return null;
      }
      map.set(key, v);
      this.skipWs();
      if (this.i >= this.text.length) {
        this.bad = true;
        return null;
      }
      const c = this.text.charAt(this.i);
      if (c === ',') {
        this.i++;
        continue;
      }
      if (c === '}') {
        this.i++;
        return J.vObj(map);
      }
      this.bad = true;
      return null;
    }
  }
}

function hexVal(code: number): number {
  if (code >= 48 && code <= 57) {
    return code - 48;
  }
  if (code >= 65 && code <= 70) {
    return code - 55;
  }
  if (code >= 97 && code <= 102) {
    return code - 87;
  }
  return -1;
}
