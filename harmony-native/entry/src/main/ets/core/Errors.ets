export class RelayError extends Error implements Error {
  kind: string = '';

  constructor(kind: string, message: string) {
    super(message);
    this.name = 'RelayError';
    this.kind = kind;
  }

  static invalidPairing(): RelayError {
    return new RelayError('invalidPairing', 'The pairing link is invalid.');
  }

  static notConnected(): RelayError {
    return new RelayError('notConnected', 'Not connected to your computer.');
  }

  static timeout(): RelayError {
    return new RelayError('timeout', 'Encrypted relay connection timed out.');
  }

  static pairingReplaced(): RelayError {
    return new RelayError('pairingReplaced', "This computer's pairing code was changed. Pair again.");
  }

  static closed(reason: string): RelayError {
    return new RelayError('closed', reason);
  }

  static unsent(reason: string): RelayError {
    return new RelayError('unsent', reason);
  }

  static upstream(reason: string): RelayError {
    return new RelayError('upstream', reason);
  }
}

export class APIError extends Error implements Error {
  status: number = 0;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'APIError';
    this.status = status;
  }
}

export class DeliveryUnknown extends Error implements Error {
  reason: string = '';

  constructor(reason: string) {
    super('The connection dropped; the message may have reached the computer.');
    this.name = 'DeliveryUnknown';
    this.reason = reason;
  }
}

function stringField(obj: Object, key: string): string {
  const rec = obj as Record<string, Object>;
  const v = rec[key];
  if (v === undefined || v === null) {
    return '';
  }
  if (typeof v === 'string') {
    return v as string;
  }
  return '';
}

export function errorMessage(e: Object | null | undefined): string {
  if (e === null || e === undefined) {
    return 'Unknown error';
  }
  if (e instanceof Error) {
    const msg = e.message;
    if (msg !== undefined && msg !== null && msg.length > 0) {
      return msg;
    }
    const name = e.name;
    return name.length > 0 ? name : 'Unknown error';
  }
  if (typeof e === 'string') {
    return e as string;
  }
  const keys: string[] = ['message', 'error', 'reason', 'detail', 'summary'];
  for (const key of keys) {
    const s = stringField(e, key);
    if (s.length > 0) {
      return s;
    }
  }
  const code = stringField(e, 'code');
  if (code.length > 0) {
    return 'Request failed (' + code + ')';
  }
  try {
    const serialized = JSON.stringify(e);
    if (serialized !== undefined && serialized !== null && serialized.length > 2) {
      return serialized;
    }
  } catch (err) {
  }
  const fallback = String(e);
  return fallback === '[object Object]' ? 'Unknown error' : fallback;
}

export function isRelayError(e: Object | null | undefined, kind: string): boolean {
  return e instanceof RelayError && e.kind === kind;
}
