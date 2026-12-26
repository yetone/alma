export class HighlightPalette {
  base: string = '#abb2bf';
  keyword: string = '#c678dd';
  string: string = '#98c379';
  comment: string = '#5c6370';
  number: string = '#d19a66';
  type: string = '#e5c07b';
  funcName: string = '#61afef';
  attr: string = '#e06c75';
  added: string = '#98c379';
  removed: string = '#e06c75';
  hunk: string = '#61afef';
}

export class HighlightSpan {
  text: string = '';
  color: string = '';

  constructor(text: string, color: string) {
    this.text = text;
    this.color = color;
  }
}

class Painter {
  private code: string;
  private base: string;
  private cursor: number = 0;
  private spans: HighlightSpan[] = [];

  constructor(code: string, base: string) {
    this.code = code;
    this.base = base;
  }

  private add(text: string, color: string): void {
    if (text.length === 0) {
      return;
    }
    if (this.spans.length > 0) {
      const last = this.spans[this.spans.length - 1];
      if (last.color === color) {
        last.text += text;
        return;
      }
    }
    this.spans.push(new HighlightSpan(text, color));
  }

  paint(start: number, end: number, color: string): void {
    const n = this.code.length;
    let s = Math.max(0, start);
    let e = Math.min(n, end);
    if (e <= s) {
      return;
    }
    if (s < this.cursor) {
      s = this.cursor;
    }
    if (e <= s) {
      return;
    }
    if (s > this.cursor) {
      this.add(this.code.substring(this.cursor, s), this.base);
    }
    this.add(this.code.substring(s, e), color);
    this.cursor = e;
  }

  finish(): HighlightSpan[] {
    if (this.cursor < this.code.length) {
      this.add(this.code.substring(this.cursor), this.base);
      this.cursor = this.code.length;
    }
    return this.spans;
  }
}

function isIdentStart(u: number): boolean {
  return (u >= 65 && u <= 90) || (u >= 97 && u <= 122) || u === 95 || u === 36;
}

function isIdentCont(u: number): boolean {
  return isIdentStart(u) || (u >= 48 && u <= 57);
}

function isDigit(u: number): boolean {
  return u >= 48 && u <= 57;
}

function isSpace(u: number): boolean {
  return u === 32 || u === 9;
}

function isHex(u: number): boolean {
  return (u >= 65 && u <= 70) || (u >= 97 && u <= 102);
}

function lowerWord(word: string): string {
  return word.toLowerCase();
}

export class Highlighter {
  static readonly maxHighlightChars: number = 60000;
  private static readonly cLikeKeywords: Set<string> = new Set<string>([
    'abstract', 'actor', 'as', 'async', 'await', 'bool', 'break', 'case', 'catch', 'chan',
    'class', 'const', 'continue', 'default', 'defer', 'deinit', 'delete', 'do', 'dynamic',
    'else', 'enum', 'export', 'extends', 'extension', 'extern', 'fallthrough', 'false',
    'fileprivate', 'final', 'finally', 'fn', 'for', 'from', 'fun', 'func', 'function',
    'get', 'go', 'guard', 'if', 'impl', 'implements', 'import', 'in', 'indirect', 'infix',
    'init', 'inline', 'inout', 'instanceof', 'interface', 'internal', 'is', 'lazy', 'let',
    'loop', 'macro', 'map', 'match', 'mod', 'move', 'mut', 'mutating', 'namespace', 'new',
    'nil', 'nonisolated', 'null', 'object', 'of', 'open', 'operator', 'optional', 'override',
    'package', 'private', 'protected', 'protocol', 'pub', 'public', 'range', 'readonly',
    'ref', 'repeat', 'required', 'return', 'sealed', 'select', 'self', 'Self', 'set',
    'some', 'static', 'struct', 'subscript', 'super', 'suspend', 'switch', 'template',
    'this', 'throw', 'throws', 'trait', 'true', 'try', 'type', 'typealias', 'typedef',
    'typeof', 'undefined', 'unsafe', 'use', 'using', 'val', 'var', 'virtual', 'void',
    'where', 'while', 'yield', 'any', 'never', 'unknown', 'number', 'string', 'boolean',
    'int', 'int8', 'int16', 'int32', 'int64', 'uint', 'uint8', 'uint16', 'uint32', 'uint64',
    'float', 'float32', 'float64', 'double', 'char', 'byte', 'rune', 'error', 'usize', 'isize'
  ]);

  private static readonly hashKeywords: Set<string> = new Set<string>([
    'and', 'as', 'assert', 'async', 'await', 'begin', 'break', 'case', 'class', 'continue',
    'def', 'del', 'do', 'done', 'echo', 'elif', 'else', 'elsif', 'end', 'ensure', 'esac',
    'except', 'exec', 'exit', 'export', 'false', 'False', 'fi', 'finally', 'for', 'from',
    'function', 'global', 'if', 'import', 'in', 'is', 'lambda', 'local', 'match', 'module',
    'nil', 'None', 'nonlocal', 'not', 'or', 'pass', 'raise', 'readonly', 'rescue', 'return',
    'self', 'set', 'shift', 'super', 'then', 'true', 'True', 'try', 'unless', 'unset',
    'until', 'when', 'while', 'with', 'yield'
  ]);

  private static readonly sqlKeywords: Set<string> = new Set<string>([
    'select', 'from', 'where', 'join', 'left', 'right', 'inner', 'outer', 'cross', 'on',
    'group', 'by', 'order', 'asc', 'desc', 'limit', 'offset', 'having', 'union', 'all',
    'distinct', 'as', 'and', 'or', 'not', 'in', 'is', 'null', 'like', 'escape', 'glob',
    'match', 'between', 'case', 'when', 'then', 'else', 'end', 'insert', 'into', 'values',
    'update', 'set', 'delete', 'create', 'alter', 'drop', 'table', 'index', 'view', 'virtual',
    'using', 'if', 'exists', 'primary', 'key', 'foreign', 'references', 'unique', 'default',
    'constraint', 'check', 'autoincrement', 'with', 'recursive', 'replace', 'ignore',
    'begin', 'commit', 'rollback', 'transaction', 'pragma', 'explain', 'query', 'plan',
    'count', 'sum', 'avg', 'min', 'max', 'coalesce', 'nullif', 'cast', 'integer', 'text',
    'real', 'blob', 'boolean', 'varchar', 'timestamp', 'true', 'false'
  ]);

  private static darkPalette(): HighlightPalette {
    const p = new HighlightPalette();
    p.base = '#abb2bf';
    p.keyword = '#c678dd';
    p.string = '#98c379';
    p.comment = '#5c6370';
    p.number = '#d19a66';
    p.type = '#e5c07b';
    p.funcName = '#61afef';
    p.attr = '#e06c75';
    p.added = '#98c379';
    p.removed = '#e06c75';
    p.hunk = '#61afef';
    return p;
  }

  private static lightPalette(): HighlightPalette {
    const p = new HighlightPalette();
    p.base = '#1c1c1e';
    p.keyword = '#aa0d91';
    p.string = '#c41a16';
    p.comment = '#007400';
    p.number = '#1c00cf';
    p.type = '#3f6e74';
    p.funcName = '#2c638b';
    p.attr = '#836c28';
    p.added = '#007400';
    p.removed = '#c41a16';
    p.hunk = '#1c00cf';
    return p;
  }

  private static family(rawLang: string): string {
    const lang = rawLang.trim().toLowerCase();
    switch (lang) {
      case 'swift':
      case 'ts':
      case 'typescript':
      case 'js':
      case 'javascript':
      case 'tsx':
      case 'jsx':
      case 'mjs':
      case 'cjs':
      case 'go':
      case 'golang':
      case 'rs':
      case 'rust':
      case 'kt':
      case 'kotlin':
      case 'java':
      case 'c':
      case 'h':
      case 'cpp':
      case 'c++':
      case 'cc':
      case 'cxx':
      case 'hpp':
      case 'objc':
      case 'objectivec':
      case 'objective-c':
      case 'm':
      case 'mm':
      case 'cs':
      case 'csharp':
      case 'c#':
      case 'dart':
      case 'scala':
      case 'php':
      case 'zig':
      case 'protobuf':
      case 'proto':
        return 'cLike';
      case 'py':
      case 'python':
      case 'py3':
      case 'sh':
      case 'bash':
      case 'zsh':
      case 'shell':
      case 'fish':
      case 'rb':
      case 'ruby':
      case 'ex':
      case 'elixir':
      case 'perl':
      case 'r':
      case 'dockerfile':
      case 'docker':
      case 'makefile':
      case 'make':
      case 'cmake':
        return 'hash';
      case 'sql':
      case 'sqlite':
      case 'postgres':
      case 'postgresql':
      case 'mysql':
        return 'sql';
      case 'json':
      case 'jsonc':
      case 'jsonl':
        return 'json';
      case 'yaml':
      case 'yml':
      case 'toml':
      case 'ini':
      case 'cfg':
      case 'conf':
      case 'env':
      case 'properties':
        return 'yaml';
      case 'html':
      case 'htm':
      case 'xml':
      case 'svg':
      case 'plist':
      case 'vue':
      case 'svelte':
        return 'xml';
      case 'css':
      case 'scss':
      case 'sass':
      case 'less':
        return 'css';
      case 'diff':
      case 'patch':
        return 'diff';
      case 'md':
      case 'markdown':
      case 'mdx':
        return 'markdown';
      default:
        return '';
    }
  }

  static highlight(code: string, language: string, dark: boolean): HighlightSpan[] | null {
    const fam = Highlighter.family(language);
    if (fam.length === 0 || code.length > Highlighter.maxHighlightChars) {
      return null;
    }
    const pal = dark ? Highlighter.darkPalette() : Highlighter.lightPalette();
    const p = new Painter(code, pal.base);
    switch (fam) {
      case 'diff':
        Highlighter.paintDiff(p, code, pal);
        break;
      case 'markdown':
        Highlighter.paintMarkdown(p, code, pal);
        break;
      case 'json':
        Highlighter.paintJSON(p, code, pal);
        break;
      case 'yaml':
        Highlighter.paintYAML(p, code, pal);
        break;
      case 'xml':
        Highlighter.paintXML(p, code, pal);
        break;
      case 'css':
        Highlighter.paintCSS(p, code, pal);
        break;
      case 'cLike':
        Highlighter.paintCode(p, code, pal, Highlighter.cLikeKeywords, false, false);
        break;
      case 'hash':
        Highlighter.paintCode(p, code, pal, Highlighter.hashKeywords, true, false);
        break;
      case 'sql':
        Highlighter.paintCode(p, code, pal, Highlighter.sqlKeywords, false, true);
        break;
      default:
        return null;
    }
    return p.finish();
  }

  private static scanLineEnd(code: string, i: number, n: number): number {
    let j = i;
    while (j < n && code.charCodeAt(j) !== 10) {
      j++;
    }
    return j;
  }

  private static scanQuoted(code: string, start: number, n: number, quote: number, multiline: boolean): number {
    let j = start + 1;
    while (j < n) {
      const c = code.charCodeAt(j);
      if (c === 92) {
        j += 2;
        continue;
      }
      if (c === quote) {
        return j + 1;
      }
      if (!multiline && c === 10) {
        return j;
      }
      j++;
    }
    return n;
  }

  private static scanNumber(code: string, start: number, n: number): number {
    let j = start;
    if (j + 1 < n && code.charCodeAt(j) === 48) {
      const next = code.charCodeAt(j + 1);
      if (next === 120 || next === 88 || next === 98 || next === 66) {
        j += 2;
        while (j < n) {
          const c = code.charCodeAt(j);
          if (isDigit(c) || isHex(c) || c === 95) {
            j++;
          } else {
            break;
          }
        }
        return j;
      }
    }
    while (j < n) {
      const c = code.charCodeAt(j);
      if (isDigit(c) || c === 46 || c === 95 || c === 101 || c === 69) {
        j++;
      } else {
        break;
      }
    }
    return j;
  }

  private static paintCode(
    p: Painter,
    code: string,
    pal: HighlightPalette,
    keywords: Set<string>,
    hashComment: boolean,
    sql: boolean
  ): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      const c = code.charCodeAt(i);
      if (!hashComment && c === 47 && i + 1 < n && code.charCodeAt(i + 1) === 47) {
        const end = Highlighter.scanLineEnd(code, i + 2, n);
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if (hashComment && c === 35) {
        const end = Highlighter.scanLineEnd(code, i + 1, n);
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if (sql && c === 45 && i + 1 < n && code.charCodeAt(i + 1) === 45) {
        const end = Highlighter.scanLineEnd(code, i + 2, n);
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if (c === 47 && i + 1 < n && code.charCodeAt(i + 1) === 42) {
        let j = i + 2;
        while (j + 1 < n && !(code.charCodeAt(j) === 42 && code.charCodeAt(j + 1) === 47)) {
          j++;
        }
        const end = j + 1 < n ? j + 2 : n;
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if ((c === 34 || c === 39) && i + 2 < n && code.charCodeAt(i + 1) === c && code.charCodeAt(i + 2) === c) {
        let j = i + 3;
        while (j + 2 < n && !(code.charCodeAt(j) === c && code.charCodeAt(j + 1) === c && code.charCodeAt(j + 2) === c)) {
          if (code.charCodeAt(j) === 92) {
            j += 2;
          } else {
            j++;
          }
        }
        const end = j + 2 < n ? j + 3 : n;
        p.paint(i, end, pal.string);
        i = end;
        continue;
      }
      if (c === 34 || c === 39 || c === 96) {
        const end = Highlighter.scanQuoted(code, i, n, c, c === 96);
        p.paint(i, end, pal.string);
        i = end;
        continue;
      }
      if (c === 64 && i + 1 < n && isIdentStart(code.charCodeAt(i + 1))) {
        let j = i + 2;
        while (j < n && isIdentCont(code.charCodeAt(j))) {
          j++;
        }
        p.paint(i, j, pal.attr);
        i = j;
        continue;
      }
      if (isDigit(c)) {
        const end = Highlighter.scanNumber(code, i, n);
        p.paint(i, end, pal.number);
        i = end;
        continue;
      }
      if (isIdentStart(c)) {
        let j = i + 1;
        while (j < n && isIdentCont(code.charCodeAt(j))) {
          j++;
        }
        const word = code.substring(i, j);
        const key = sql ? lowerWord(word) : word;
        if (keywords.has(key)) {
          p.paint(i, j, pal.keyword);
        } else {
          let k = j;
          while (k < n && isSpace(code.charCodeAt(k))) {
            k++;
          }
          if (k < n && code.charCodeAt(k) === 40) {
            p.paint(i, j, pal.funcName);
          } else if (c >= 65 && c <= 90) {
            p.paint(i, j, pal.type);
          }
        }
        i = j;
        continue;
      }
      i++;
    }
  }

  private static paintJSON(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      const c = code.charCodeAt(i);
      if (c === 47 && i + 1 < n && code.charCodeAt(i + 1) === 47) {
        const end = Highlighter.scanLineEnd(code, i + 2, n);
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if (c === 34) {
        const end = Highlighter.scanQuoted(code, i, n, 34, false);
        let k = end;
        while (k < n && isSpace(code.charCodeAt(k))) {
          k++;
        }
        const isKey = k < n && code.charCodeAt(k) === 58;
        p.paint(i, end, isKey ? pal.attr : pal.string);
        i = end;
        continue;
      }
      if (isDigit(c) || (c === 45 && i + 1 < n && isDigit(code.charCodeAt(i + 1)))) {
        const end = Highlighter.scanNumber(code, c === 45 ? i + 1 : i, n);
        p.paint(i, end, pal.number);
        i = end;
        continue;
      }
      if (isIdentStart(c)) {
        let j = i + 1;
        while (j < n && isIdentCont(code.charCodeAt(j))) {
          j++;
        }
        const w = code.substring(i, j);
        if (w === 'true' || w === 'false' || w === 'null') {
          p.paint(i, j, pal.keyword);
        }
        i = j;
        continue;
      }
      i++;
    }
  }

  private static paintYAML(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      const lineEnd = Highlighter.scanLineEnd(code, i, n);
      let start = i;
      while (start < lineEnd && isSpace(code.charCodeAt(start))) {
        start++;
      }
      if (start < lineEnd && code.charCodeAt(start) === 35) {
        p.paint(start, lineEnd, pal.comment);
      } else if (start < lineEnd && code.charCodeAt(start) === 91) {
        p.paint(start, lineEnd, pal.type);
      } else {
        let sep = -1;
        let k = start;
        while (k < lineEnd) {
          const ch = code.charCodeAt(k);
          if (ch === 58 || ch === 61) {
            sep = k;
            break;
          }
          if (ch === 34 || ch === 39 || ch === 35) {
            break;
          }
          k++;
        }
        if (sep > start) {
          p.paint(start, sep, pal.attr);
          let v = sep + 1;
          while (v < lineEnd) {
            const ch = code.charCodeAt(v);
            if (ch === 35) {
              p.paint(v, lineEnd, pal.comment);
              break;
            }
            if (ch === 34 || ch === 39) {
              const end = Highlighter.scanQuoted(code, v, lineEnd, ch, false);
              p.paint(v, end, pal.string);
              v = end;
              continue;
            }
            if (isDigit(ch)) {
              const end = Highlighter.scanNumber(code, v, lineEnd);
              p.paint(v, end, pal.number);
              v = end;
              continue;
            }
            if (isIdentStart(ch)) {
              let e = v + 1;
              while (e < lineEnd && isIdentCont(code.charCodeAt(e))) {
                e++;
              }
              const w = code.substring(v, e);
              if (w === 'true' || w === 'false' || w === 'null' || w === 'yes' || w === 'no') {
                p.paint(v, e, pal.keyword);
              }
              v = e;
              continue;
            }
            v++;
          }
        }
      }
      i = lineEnd < n ? lineEnd + 1 : n;
    }
  }

  private static paintXML(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      if (code.charCodeAt(i) === 60) {
        if (i + 3 < n && code.charCodeAt(i + 1) === 33 && code.charCodeAt(i + 2) === 45 && code.charCodeAt(i + 3) === 45) {
          let j = i + 4;
          while (j + 2 < n && !(code.charCodeAt(j) === 45 && code.charCodeAt(j + 1) === 45 && code.charCodeAt(j + 2) === 62)) {
            j++;
          }
          const end = j + 2 < n ? j + 3 : n;
          p.paint(i, end, pal.comment);
          i = end;
          continue;
        }
        let j = i + 1;
        if (j < n) {
          const ch = code.charCodeAt(j);
          if (ch === 47 || ch === 33 || ch === 63) {
            j++;
          }
        }
        const tagStart = j;
        while (j < n) {
          const ch = code.charCodeAt(j);
          if (isIdentCont(ch) || ch === 45 || ch === 58) {
            j++;
          } else {
            break;
          }
        }
        p.paint(tagStart, j, pal.attr);
        while (j < n && code.charCodeAt(j) !== 62) {
          const ch = code.charCodeAt(j);
          if (ch === 34 || ch === 39) {
            const end = Highlighter.scanQuoted(code, j, n, ch, true);
            p.paint(j, end, pal.string);
            j = end;
          } else if (isIdentStart(ch)) {
            let e = j + 1;
            while (e < n) {
              const ec = code.charCodeAt(e);
              if (isIdentCont(ec) || ec === 45 || ec === 58) {
                e++;
              } else {
                break;
              }
            }
            p.paint(j, e, pal.number);
            j = e;
          } else {
            j++;
          }
        }
        i = j < n ? j + 1 : n;
        continue;
      }
      i++;
    }
  }

  private static paintCSS(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    let inBlock = false;
    while (i < n) {
      const c = code.charCodeAt(i);
      if (c === 47 && i + 1 < n && code.charCodeAt(i + 1) === 42) {
        let j = i + 2;
        while (j + 1 < n && !(code.charCodeAt(j) === 42 && code.charCodeAt(j + 1) === 47)) {
          j++;
        }
        const end = j + 1 < n ? j + 2 : n;
        p.paint(i, end, pal.comment);
        i = end;
        continue;
      }
      if (c === 123) {
        inBlock = true;
        i++;
        continue;
      }
      if (c === 125) {
        inBlock = false;
        i++;
        continue;
      }
      if (c === 34 || c === 39) {
        const end = Highlighter.scanQuoted(code, i, n, c, false);
        p.paint(i, end, pal.string);
        i = end;
        continue;
      }
      if (c === 35 && inBlock) {
        let j = i + 1;
        while (j < n) {
          const h = code.charCodeAt(j);
          if (isDigit(h) || isHex(h)) {
            j++;
          } else {
            break;
          }
        }
        p.paint(i, j, pal.number);
        i = j;
        continue;
      }
      if (isDigit(c)) {
        let end = Highlighter.scanNumber(code, i, n);
        while (end < n) {
          const u = code.charCodeAt(end);
          if ((u >= 97 && u <= 122) || u === 37) {
            end++;
          } else {
            break;
          }
        }
        p.paint(i, end, pal.number);
        i = end;
        continue;
      }
      if (isIdentStart(c) || c === 46 || c === 64 || c === 45) {
        let j = i + 1;
        while (j < n) {
          const u = code.charCodeAt(j);
          if (isIdentCont(u) || u === 45) {
            j++;
          } else {
            break;
          }
        }
        if (c === 64) {
          p.paint(i, j, pal.keyword);
        } else if (!inBlock) {
          p.paint(i, j, pal.type);
        } else {
          let k = j;
          while (k < n && isSpace(code.charCodeAt(k))) {
            k++;
          }
          if (k < n && code.charCodeAt(k) === 58) {
            p.paint(i, j, pal.funcName);
          }
        }
        i = j;
        continue;
      }
      i++;
    }
  }

  private static paintDiff(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      const end = Highlighter.scanLineEnd(code, i, n);
      if (i < end) {
        const c = code.charCodeAt(i);
        if (c === 43) {
          p.paint(i, end, pal.added);
        } else if (c === 45) {
          p.paint(i, end, pal.removed);
        } else if (c === 64) {
          p.paint(i, end, pal.hunk);
        }
      }
      i = end < n ? end + 1 : n;
    }
  }

  private static paintMarkdown(p: Painter, code: string, pal: HighlightPalette): void {
    const n = code.length;
    let i = 0;
    while (i < n) {
      const end = Highlighter.scanLineEnd(code, i, n);
      let start = i;
      while (start < end && isSpace(code.charCodeAt(start))) {
        start++;
      }
      if (start < end && code.charCodeAt(start) === 35) {
        p.paint(start, end, pal.attr);
      } else if (start + 2 < end && code.charCodeAt(start) === 96 && code.charCodeAt(start + 1) === 96 && code.charCodeAt(start + 2) === 96) {
        p.paint(start, end, pal.keyword);
      } else {
        let k = start;
        while (k < end) {
          if (code.charCodeAt(k) === 96) {
            const e = Highlighter.scanQuoted(code, k, end, 96, false);
            p.paint(k, e, pal.string);
            k = e;
          } else {
            k++;
          }
        }
      }
      i = end < n ? end + 1 : n;
    }
  }
}
