import { base64UrlDecode, base64UrlEncode, subBytes, utf8Decode, utf8Encode } from './Bytes';
import { RelayError } from './Errors';
import { J } from './Json';

function copyMap(src: Map<string, J>): Map<string, J> {
  const out = new Map<string, J>();
  src.forEach((v: J, k: string) => {
    out.set(k, v);
  });
  return out;
}

export class InnerFrame {
  static encode(frame: Map<string, J>, binary: boolean): Uint8Array {
    const bj = frame.get('b');
    const bytes: Uint8Array | null = bj === undefined ? null : bj.asBytes();
    const tj = frame.get('t');
    const sType: string = tj === undefined ? '' : (tj.asString() ?? '');
    if (binary) {
      let field = '';
      let payload: Uint8Array | null = null;
      if (bytes !== null) {
        field = 'b';
        payload = bytes;
      } else if (sType === 'wmsg') {
        const sj = frame.get('s');
        if (sj !== undefined && sj.isStr()) {
          field = 's';
          payload = utf8Encode(sj.asString() ?? '');
        }
      }
      if (field.length > 0 && payload !== null) {
        const header = copyMap(frame);
        header.delete(field);
        header.set('$', J.vStr(field));
        const headBytes = utf8Encode(J.vObj(header).text());
        const out = new Uint8Array(5 + headBytes.length + payload.length);
        out[0] = 0;
        const hl = headBytes.length;
        out[1] = Math.floor(hl / 16777216) & 0xFF;
        out[2] = Math.floor(hl / 65536) & 0xFF;
        out[3] = Math.floor(hl / 256) & 0xFF;
        out[4] = hl & 0xFF;
        out.set(headBytes, 5);
        out.set(payload, 5 + hl);
        return out;
      }
    }
    if (bytes !== null) {
      const copy = copyMap(frame);
      copy.set('b', J.vStr(base64UrlEncode(bytes)));
      return utf8Encode(J.vObj(copy).text());
    }
    return utf8Encode(J.vObj(frame).text());
  }

  static decode(plaintext: Uint8Array): Map<string, J> {
    if (plaintext.length > 0 && plaintext[0] === 0) {
      if (plaintext.length < 5) {
        throw new RelayError('crypto', 'E2E frame header truncated');
      }
      const headLen = plaintext[1] * 16777216 + plaintext[2] * 65536 + plaintext[3] * 256 + plaintext[4];
      if (5 + headLen > plaintext.length) {
        throw new RelayError('crypto', 'E2E frame header truncated');
      }
      const headBytes = subBytes(plaintext, 5, 5 + headLen);
      const hj = J.parseBytes(headBytes);
      if (hj === null || !hj.isObj()) {
        throw new RelayError('crypto', 'E2E frame header is not an object');
      }
      const headerObj = hj.asObject();
      if (headerObj === null) {
        throw new RelayError('crypto', 'E2E frame header is not an object');
      }
      const frame = copyMap(headerObj);
      const fieldJ = frame.get('$');
      const field: string | null = fieldJ === undefined ? null : fieldJ.asString();
      frame.delete('$');
      const z = frame.get('z');
      const isCompressed = z !== undefined && z.asInt() === 1;
      frame.delete('z');
      if (isCompressed) {
        throw new RelayError('crypto', 'Compressed E2E frames are not supported');
      }
      const payload = subBytes(plaintext, 5 + headLen, plaintext.length);
      if (field === 's') {
        frame.set('s', J.vStr(utf8Decode(payload)));
      } else {
        frame.set('b', J.vBytes(payload));
      }
      return frame;
    }
    const j = J.parseBytes(plaintext);
    if (j === null || !j.isObj()) {
      throw new RelayError('crypto', 'E2E frame is not an object');
    }
    const obj = j.asObject();
    if (obj === null) {
      throw new RelayError('crypto', 'E2E frame is not an object');
    }
    const frame = copyMap(obj);
    const bj = frame.get('b');
    if (bj !== undefined && bj.isStr()) {
      const decoded = base64UrlDecode(bj.asString() ?? '');
      if (decoded === null) {
        throw new RelayError('crypto', 'E2E frame has bad base64');
      }
      frame.set('b', J.vBytes(decoded));
    }
    return frame;
  }
}
