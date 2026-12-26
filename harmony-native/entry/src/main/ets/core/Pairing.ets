import { hexEncode, sha256, utf8Encode } from './Bytes';
import { cryptoRandomUuid } from './Crypto';
import { J } from './Json';
import { SecureStore } from './SecureStore';
import { Store } from './Store';

export function urlScheme(url: string): string {
  const i = url.indexOf('://');
  if (i < 0) {
    return '';
  }
  return url.substring(0, i).toLowerCase();
}

export function urlHost(url: string): string {
  const i = url.indexOf('://');
  if (i < 0) {
    return url;
  }
  let rest = url.substring(i + 3);
  const end = rest.search(/[\/?#]/);
  if (end >= 0) {
    rest = rest.substring(0, end);
  }
  const at = rest.lastIndexOf('@');
  if (at >= 0) {
    rest = rest.substring(at + 1);
  }
  if (rest.startsWith('[')) {
    const close = rest.indexOf(']');
    if (close >= 0) {
      return rest.substring(1, close).toLowerCase();
    }
  }
  const colon = rest.lastIndexOf(':');
  if (colon >= 0) {
    rest = rest.substring(0, colon);
  }
  return rest.toLowerCase();
}

export function urlAuthority(url: string): string {
  const i = url.indexOf('://');
  if (i < 0) {
    return '';
  }
  let rest = url.substring(i + 3);
  const end = rest.search(/[\/?#]/);
  if (end >= 0) {
    rest = rest.substring(0, end);
  }
  const at = rest.lastIndexOf('@');
  if (at >= 0) {
    rest = rest.substring(at + 1);
  }
  return rest;
}

export function urlPath(url: string): string {
  const i = url.indexOf('://');
  if (i < 0) {
    return '';
  }
  let rest = url.substring(i + 3);
  const q = rest.indexOf('?');
  if (q >= 0) {
    rest = rest.substring(0, q);
  }
  const h = rest.indexOf('#');
  if (h >= 0) {
    rest = rest.substring(0, h);
  }
  const slash = rest.indexOf('/');
  if (slash < 0) {
    return '/';
  }
  return rest.substring(slash);
}

function decodeQueryPart(s: string): string {
  const spaced = s.replace(/\+/g, ' ');
  try {
    return decodeURIComponent(spaced);
  } catch (e) {
    return spaced;
  }
}

function queryParam(query: string, name: string): string | null {
  if (query.length === 0) {
    return null;
  }
  const parts = query.split('&');
  for (const part of parts) {
    if (part.length === 0) {
      continue;
    }
    const eq = part.indexOf('=');
    const rawKey = eq >= 0 ? part.substring(0, eq) : part;
    const rawVal = eq >= 0 ? part.substring(eq + 1) : '';
    if (decodeQueryPart(rawKey) === name) {
      return decodeQueryPart(rawVal);
    }
  }
  return null;
}

export class PairingLink {
  target: string = '';
  e2e: boolean = false;
  code: string = '';
  host: string = '';

  constructor(target: string, e2e: boolean, code: string) {
    this.target = target;
    this.e2e = e2e;
    this.code = code;
    const h = urlHost(target);
    this.host = h.length > 0 ? h : target;
  }

  static parse(raw: string): PairingLink | null {
    const trimmed = raw.trim();
    const colon = trimmed.indexOf(':');
    if (colon < 0) {
      return null;
    }
    if (trimmed.substring(0, colon).toLowerCase() !== 'alma') {
      return null;
    }
    let rest = trimmed.substring(colon + 1);
    while (rest.startsWith('/')) {
      rest = rest.substring(1);
    }
    const hash = rest.indexOf('#');
    if (hash >= 0) {
      rest = rest.substring(0, hash);
    }
    let query = '';
    const qm = rest.indexOf('?');
    if (qm >= 0) {
      query = rest.substring(qm + 1);
      rest = rest.substring(0, qm);
    }
    const slash = rest.indexOf('/');
    const route = slash >= 0 ? rest.substring(0, slash) : rest;
    if (route !== 'connect') {
      return null;
    }
    const u = queryParam(query, 'u');
    if (u === null || u.length === 0) {
      return null;
    }
    const scheme = urlScheme(u);
    if (scheme !== 'https' && scheme !== 'http') {
      return null;
    }
    if (urlHost(u).length === 0) {
      return null;
    }
    const e2eParam = queryParam(query, 'e2e');
    const code = queryParam(query, 'k') ?? '';
    const e2e = e2eParam === '1' && code.length > 0;
    return new PairingLink(u, e2e, code);
  }
}

export class Pairing {
  id: string = '';
  link: PairingLink = new PairingLink('', false, '');
  pairedAt: number = 0;
  name: string | null = null;
  deviceId: string | null = null;
  noDisplay: boolean = false;

  constructor(id: string, link: PairingLink, pairedAt: number, name: string | null, deviceId: string | null, noDisplay: boolean) {
    this.id = id;
    this.link = link;
    this.pairedAt = pairedAt;
    this.name = name;
    this.deviceId = deviceId;
    this.noDisplay = noDisplay;
  }

  title(): string {
    return this.name !== null && this.name.length > 0 ? this.name : this.link.host;
  }

  pushKey(): string | null {
    if (!this.link.e2e || this.link.code.length === 0) {
      return null;
    }
    const digest = sha256(utf8Encode(this.link.code.trim()));
    return hexEncode(digest).substring(0, 16);
  }

  isSameMac(other: PairingLink): boolean {
    return this.link.target === other.target && this.link.code === other.code;
  }

  isSameComputer(other: Pairing): boolean {
    if (this.deviceId !== null && this.deviceId === other.deviceId) {
      return true;
    }
    return this.link.e2e && other.link.e2e && this.link.code.length > 0 && this.link.code === other.link.code;
  }
}

export class MacIdentity {
  name: string | null = null;
  deviceId: string | null = null;
  noDisplay: boolean = false;

  static clean(s: string | null): string | null {
    if (s === null) {
      return null;
    }
    const t = s.trim();
    return t.length > 0 ? t : null;
  }

  static fromHealth(json: J | null): MacIdentity {
    const out = new MacIdentity();
    if (json === null) {
      return out;
    }
    out.name = MacIdentity.clean(json.str('name'));
    out.deviceId = MacIdentity.clean(json.str('deviceId'));
    const disp = json.get('display');
    out.noDisplay = disp !== null && disp.asBool() === false;
    return out;
  }
}

export class PairingStore {
  static readonly listKey: string = 'pairings.v2';
  static readonly activeKey: string = 'pairings.active';

  static codeKey(id: string): string {
    return 'connectCode.' + id;
  }

  static rows(): J[] {
    const text = Store.kv.get(PairingStore.listKey);
    if (text === null) {
      return [];
    }
    const parsed = J.parse(text);
    if (parsed === null) {
      return [];
    }
    const arr = parsed.asArray();
    return arr === null ? [] : arr;
  }

  static writeRows(rows: J[]): void {
    Store.kv.set(PairingStore.listKey, J.vArr(rows).text());
  }

  static rowJson(id: string, target: string, e2e: boolean, pairedAt: number, name: string | null, deviceId: string | null, noDisplay: boolean): J {
    const map = new Map<string, J>();
    map.set('id', J.vStr(id));
    map.set('target', J.vStr(target));
    map.set('e2e', J.vBool(e2e));
    map.set('pairedAt', J.vNum(pairedAt));
    if (name !== null) {
      map.set('name', J.vStr(name));
    }
    if (deviceId !== null) {
      map.set('deviceId', J.vStr(deviceId));
    }
    map.set('noDisplay', J.vBool(noDisplay));
    return J.vObj(map);
  }

  static loadRows(): Pairing[] {
    const out: Pairing[] = [];
    for (const row of PairingStore.rows()) {
      if (!row.isObj()) {
        continue;
      }
      const id = row.str('id');
      const target = row.str('target');
      if (id === null || target === null) {
        continue;
      }
      const scheme = urlScheme(target);
      if (scheme !== 'http' && scheme !== 'https') {
        continue;
      }
      const e2e = row.bool('e2e') ?? false;
      const code = e2e ? (SecureStore.get(PairingStore.codeKey(id)) ?? '') : '';
      if (e2e && code.length === 0) {
        continue;
      }
      const pairedAt = row.num('pairedAt') ?? 0;
      const name = row.str('name');
      const deviceId = row.str('deviceId');
      const noDisplay = row.bool('noDisplay') ?? false;
      const link = new PairingLink(target, e2e, code);
      out.push(new Pairing(id, link, pairedAt, name, deviceId, noDisplay));
    }
    return out;
  }

  static loadAll(): Pairing[] {
    return PairingStore.loadRows();
  }

  static activeId(): string | null {
    const v = Store.kv.get(PairingStore.activeKey);
    return v === null || v.length === 0 ? null : v;
  }

  static setActiveId(id: string | null): void {
    if (id === null || id.length === 0) {
      Store.kv.del(PairingStore.activeKey);
    } else {
      Store.kv.set(PairingStore.activeKey, id);
    }
  }

  static save(link: PairingLink): Pairing {
    const all = PairingStore.rows();
    let existing: Pairing | null = null;
    for (const p of PairingStore.loadRows()) {
      if (p.isSameMac(link)) {
        existing = p;
        break;
      }
    }
    const id = existing !== null ? existing.id : cryptoRandomUuid();
    if (link.e2e) {
      SecureStore.set(PairingStore.codeKey(id), link.code);
    } else {
      SecureStore.del(PairingStore.codeKey(id));
    }
    const now = Date.now();
    const row = PairingStore.rowJson(id, link.target, link.e2e, now,
      existing !== null ? existing.name : null,
      existing !== null ? existing.deviceId : null,
      existing !== null ? existing.noDisplay : false);
    let replaced = false;
    for (let i = 0; i < all.length; i++) {
      if (all[i].str('id') === id) {
        all[i] = row;
        replaced = true;
        break;
      }
    }
    if (!replaced) {
      all.push(row);
    }
    PairingStore.writeRows(all);
    return new Pairing(id, link, now,
      existing !== null ? existing.name : null,
      existing !== null ? existing.deviceId : null,
      existing !== null ? existing.noDisplay : false);
  }

  static setIdentity(name: string | null, deviceId: string | null, noDisplay: boolean, id: string): void {
    const all = PairingStore.rows();
    for (let i = 0; i < all.length; i++) {
      const row = all[i];
      if (!row.isObj() || row.str('id') !== id) {
        continue;
      }
      const curName = row.str('name');
      const curDeviceId = row.str('deviceId');
      const curNoDisplay = row.bool('noDisplay') ?? false;
      if (curName === name && curDeviceId === deviceId && curNoDisplay === noDisplay) {
        return;
      }
      const map = new Map<string, J>();
      row.o.forEach((v: J, k: string) => {
        map.set(k, v.clone());
      });
      if (name === null) {
        map.delete('name');
      } else {
        map.set('name', J.vStr(name));
      }
      if (deviceId === null) {
        map.delete('deviceId');
      } else {
        map.set('deviceId', J.vStr(deviceId));
      }
      map.set('noDisplay', J.vBool(noDisplay));
      all[i] = J.vObj(map);
      PairingStore.writeRows(all);
      return;
    }
  }

  static duplicates(pairings: Pairing[], active: string | null): string[] {
    const drop: string[] = [];
    const seen = new Set<string>();
    for (const p of pairings) {
      if (seen.has(p.id)) {
        continue;
      }
      const group: Pairing[] = [];
      for (const q of pairings) {
        if (q.id === p.id || (q.isSameComputer(p) && !seen.has(q.id))) {
          group.push(q);
        }
      }
      for (const q of group) {
        seen.add(q.id);
      }
      if (group.length <= 1) {
        continue;
      }
      let keep: Pairing | null = null;
      for (const q of group) {
        if (q.id === active) {
          keep = q;
          break;
        }
      }
      if (keep === null) {
        for (const q of group) {
          if (keep === null || q.pairedAt > keep.pairedAt) {
            keep = q;
          }
        }
      }
      for (const q of group) {
        if (keep !== null && q.id !== keep.id) {
          drop.push(q.id);
        }
      }
    }
    return drop;
  }

  static remove(id: string): void {
    const all = PairingStore.rows();
    const kept: J[] = [];
    for (const row of all) {
      if (row.str('id') !== id) {
        kept.push(row);
      }
    }
    PairingStore.writeRows(kept);
    SecureStore.del(PairingStore.codeKey(id));
    if (PairingStore.activeId() === id) {
      PairingStore.setActiveId(null);
    }
  }
}

export class DeviceIdentity {
  static readonly header: string = 'x-alma-device';

  static key(link: PairingLink): string {
    const digest = sha256(utf8Encode(link.target + '|' + link.code));
    return 'deviceId.' + hexEncode(digest).substring(0, 24);
  }

  static id(link: PairingLink): string {
    const k = DeviceIdentity.key(link);
    const existing = SecureStore.get(k);
    if (existing !== null && existing.length > 0) {
      return existing;
    }
    const fresh = cryptoRandomUuid();
    SecureStore.set(k, fresh);
    return fresh;
  }

  static forget(link: PairingLink): void {
    SecureStore.del(DeviceIdentity.key(link));
  }
}

export class BackendIdentity {
  deviceId: string = '';
  onRevoked: () => void;

  constructor(deviceId: string, onRevoked: () => void) {
    this.deviceId = deviceId;
    this.onRevoked = onRevoked;
  }

  headers(headers: Map<string, string>): Map<string, string> {
    const h = new Map<string, string>();
    headers.forEach((v: string, k: string) => {
      h.set(k, v);
    });
    h.set(DeviceIdentity.header, this.deviceId);
    return h;
  }

  inspect(status: number, body: J | null): void {
    if (status === 403 && body !== null && body.str('error') === 'device_revoked') {
      this.onRevoked();
    }
  }
}
