import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import {
  base64UrlEncode,
  concatBytes,
  copyBytes,
  hexEncode,
  hkdfSha256,
  hmacSha256,
  sha256,
  subBytes,
  utf8Encode
} from './Bytes';
import { RelayError } from './Errors';

const PROTOCOL_LABEL: string = 'alma-relay-e2e/v1';
const P256_SPKI_PREFIX: Uint8Array = new Uint8Array([
  48, 89, 48, 19, 6, 7, 42, 134, 72, 206, 61, 2, 1, 6, 8, 42, 134, 72, 206, 61, 3, 1, 7, 3, 66, 0, 4
]);

export function randomBytes(len: number): Uint8Array {
  const rand = cryptoFramework.createRandom();
  const blob: cryptoFramework.DataBlob = rand.generateRandomSync(len);
  return copyBytes(blob.data);
}

export function cryptoRandomUuid(): string {
  const b = randomBytes(16);
  b[6] = (b[6] & 0x0F) | 0x40;
  b[8] = (b[8] & 0x3F) | 0x80;
  const h = hexEncode(b);
  return h.substring(0, 8) + '-' + h.substring(8, 12) + '-' + h.substring(12, 16) + '-' + h.substring(16, 20) + '-' + h.substring(20, 32);
}

export class EccKey {
  pair: cryptoFramework.KeyPair;
  pubRaw: Uint8Array;

  constructor(pair: cryptoFramework.KeyPair, pubRaw: Uint8Array) {
    this.pair = pair;
    this.pubRaw = pubRaw;
  }

  static generate(): EccKey {
    const gen = cryptoFramework.createAsyKeyGenerator('ECC256');
    const pair: cryptoFramework.KeyPair = gen.generateKeyPairSync();
    const spki: Uint8Array = pair.pubKey.getEncoded().data;
    if (spki.length < 65) {
      throw new RelayError('crypto', 'Unexpected public key encoding');
    }
    const raw = subBytes(spki, spki.length - 65, spki.length);
    if (raw[0] !== 0x04) {
      throw new RelayError('crypto', 'Unexpected public key point');
    }
    return new EccKey(pair, raw);
  }

  ecdh(peerRaw: Uint8Array): Uint8Array {
    if (peerRaw.length !== 65 || peerRaw[0] !== 0x04) {
      throw new RelayError('crypto', 'Unexpected peer public key');
    }
    const der = concatBytes([P256_SPKI_PREFIX, peerRaw]);
    const blob: cryptoFramework.DataBlob = { data: der };
    const gen = cryptoFramework.createAsyKeyGenerator('ECC256');
    const peerPair: cryptoFramework.KeyPair = gen.convertKeySync(blob, null);
    const ka = cryptoFramework.createKeyAgreement('ECC256');
    const secret: cryptoFramework.DataBlob = ka.generateSecretSync(this.pair.priKey, peerPair.pubKey);
    return copyBytes(secret.data);
  }
}

export class SessionKeys {
  c2s: Uint8Array;
  s2c: Uint8Array;
  confirmResponder: Uint8Array;
  confirmInitiator: Uint8Array;

  constructor(c2s: Uint8Array, s2c: Uint8Array, confirmResponder: Uint8Array, confirmInitiator: Uint8Array) {
    this.c2s = c2s;
    this.s2c = s2c;
    this.confirmResponder = confirmResponder;
    this.confirmInitiator = confirmInitiator;
  }
}

export function routingToken(code: string): string {
  const key = hkdfSha256(utf8Encode(code), utf8Encode(PROTOCOL_LABEL + '/routing'), new Uint8Array(0), 16);
  return base64UrlEncode(key);
}

export function pairingReplacedProof(code: string, nonce: Uint8Array): Uint8Array {
  const data = concatBytes([utf8Encode('alma-pairing-replaced'), nonce]);
  return hmacSha256(utf8Encode(code), data);
}

export function deriveSessionKeys(
  privateKey: EccKey,
  peerPublicKeyRaw: Uint8Array,
  code: string,
  initiatorPublicKeyRaw: Uint8Array,
  responderPublicKeyRaw: Uint8Array,
  initiatorNonce: Uint8Array,
  responderNonce: Uint8Array
): SessionKeys {
  const shared = privateKey.ecdh(peerPublicKeyRaw);
  const transcriptInput = concatBytes([
    utf8Encode(PROTOCOL_LABEL),
    initiatorPublicKeyRaw,
    responderPublicKeyRaw,
    initiatorNonce,
    responderNonce
  ]);
  const transcript = sha256(transcriptInput);
  const salt = utf8Encode(code);
  const c2s = hkdfSha256(shared, salt, concatBytes([utf8Encode('c2s|'), transcript]), 32);
  const s2c = hkdfSha256(shared, salt, concatBytes([utf8Encode('s2c|'), transcript]), 32);
  const confirmResponder = hkdfSha256(shared, salt, concatBytes([utf8Encode('confirm-r|'), transcript]), 32);
  const confirmInitiator = hkdfSha256(shared, salt, concatBytes([utf8Encode('confirm-i|'), transcript]), 32);
  return new SessionKeys(c2s, s2c, confirmResponder, confirmInitiator);
}

export class ReplayWindow {
  static readonly size: number = 1024;
  next: number = 0;
  seen: Uint32Array = new Uint32Array(32);

  fresh(c: number): boolean {
    if (c >= this.next) {
      return true;
    }
    if (this.next - c > ReplayWindow.size) {
      return false;
    }
    const i = c % ReplayWindow.size;
    const word = Math.floor(i / 32);
    const bit = i % 32;
    const mask = (1 << bit) >>> 0;
    return (this.seen[word] & mask) === 0;
  }

  accept(c: number): void {
    if (c >= this.next) {
      if (c - this.next >= ReplayWindow.size) {
        for (let w = 0; w < this.seen.length; w++) {
          this.seen[w] = 0;
        }
      } else {
        let n = this.next;
        while (n < c) {
          const i = n % ReplayWindow.size;
          const word = Math.floor(i / 32);
          const bit = i % 32;
          const mask = (1 << bit) >>> 0;
          this.seen[word] = (this.seen[word] & (~mask)) >>> 0;
          n++;
        }
      }
      this.next = c + 1;
    }
    const i = c % ReplayWindow.size;
    const word = Math.floor(i / 32);
    const bit = i % 32;
    const mask = (1 << bit) >>> 0;
    this.seen[word] = (this.seen[word] | mask) >>> 0;
  }
}

function readBeCounter(frame: Uint8Array, off: number): number {
  let v = 0;
  for (let i = 0; i < 8; i++) {
    v = v * 256 + frame[off + i];
  }
  return v;
}

function writeBeCounter(out: Uint8Array, off: number, value: number): void {
  let v = value;
  for (let i = 7; i >= 0; i--) {
    out[off + i] = v % 256;
    v = Math.floor(v / 256);
  }
}

export class AeadStream {
  symKey: cryptoFramework.SymKey;
  counter: number = 0;
  window: ReplayWindow = new ReplayWindow();

  constructor(key: Uint8Array) {
    const gen = cryptoFramework.createSymKeyGenerator('AES256');
    const keyBlob: cryptoFramework.DataBlob = { data: key };
    this.symKey = gen.convertKeySync(keyBlob);
  }

  seal(plaintext: Uint8Array): Uint8Array {
    const nonce = new Uint8Array(12);
    writeBeCounter(nonce, 4, this.counter);
    this.counter = this.counter + 1;
    const ivBlob: cryptoFramework.DataBlob = { data: nonce };
    const aadBlob: cryptoFramework.DataBlob = { data: new Uint8Array(0) };
    const tagBlob: cryptoFramework.DataBlob = { data: new Uint8Array(16) };
    const params: cryptoFramework.GcmParamsSpec = {
      iv: ivBlob,
      aad: aadBlob,
      authTag: tagBlob,
      algName: 'GcmParamsSpec'
    };
    const cipher = cryptoFramework.createCipher('AES256|GCM|NoPadding');
    const dataBlob: cryptoFramework.DataBlob = { data: plaintext };
    try {
      cipher.initSync(cryptoFramework.CryptoMode.ENCRYPT_MODE, this.symKey, params);
      const out: cryptoFramework.DataBlob = cipher.doFinalSync(dataBlob);
      return concatBytes([nonce, copyBytes(out.data)]);
    } catch (e) {
      throw new RelayError('crypto', 'E2E seal failed: ' + (e as Error).message);
    }
  }

  open(frame: Uint8Array): Uint8Array | null {
    if (frame.length < 12 + 16) {
      throw new RelayError('crypto', 'E2E frame too short');
    }
    const c = readBeCounter(frame, 4);
    if (!this.window.fresh(c)) {
      return null;
    }
    const nonce = subBytes(frame, 0, 12);
    const ciphertext = subBytes(frame, 12, frame.length - 16);
    const tag = subBytes(frame, frame.length - 16, frame.length);
    const ivBlob: cryptoFramework.DataBlob = { data: nonce };
    const aadBlob: cryptoFramework.DataBlob = { data: new Uint8Array(0) };
    const tagBlob: cryptoFramework.DataBlob = { data: tag };
    const params: cryptoFramework.GcmParamsSpec = {
      iv: ivBlob,
      aad: aadBlob,
      authTag: tagBlob,
      algName: 'GcmParamsSpec'
    };
    const cipher = cryptoFramework.createCipher('AES256|GCM|NoPadding');
    const dataBlob: cryptoFramework.DataBlob = { data: ciphertext };
    let plaintext: Uint8Array;
    try {
      cipher.initSync(cryptoFramework.CryptoMode.DECRYPT_MODE, this.symKey, params);
      const out: cryptoFramework.DataBlob = cipher.doFinalSync(dataBlob);
      plaintext = copyBytes(out.data);
    } catch (e) {
      throw new RelayError('crypto', 'E2E authentication failed');
    }
    this.window.accept(c);
    return plaintext;
  }

  openInOrder(frame: Uint8Array): Uint8Array | null {
    if (frame.length < 12 + 16) {
      throw new RelayError('crypto', 'E2E frame too short');
    }
    const got = readBeCounter(frame, 4);
    if (got > this.window.next) {
      throw new RelayError('crypto', 'E2E frame out of order (expected #' + this.window.next + ', got #' + got + ')');
    }
    return this.open(frame);
  }
}
