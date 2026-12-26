export class Palette {
  background: string = '#ffffff';
  foreground: string = '#1c1c21';
  foreground2: string = '#4b4b53';
  card: string = '#ffffff';
  popover: string = '#ffffff';
  primary: string = '#45474e';
  primaryForeground: string = '#ffffff';
  secondary: string = '#f1f1f4';
  muted: string = '#f1f1f4';
  pillHover: string = '#e9e9ee';
  mutedForeground: string = '#85858d';
  control: string = '#63636b';
  border: string = '#e3e3e8';
  line2: string = '#ececf0';
  input: string = '#e3e3e8';
  selection: string = '#ececef';
  destructive: string = '#d64545';
  chatUser: string = '#f1f1f4';
  chatUserForeground: string = '#1c1c21';
  grouped: string = '#f4f4f6';
  cell: string = '#ffffff';
  cardSoft: string = '#f4f4f6';
  composer: string = '#f1f1f4';
  code: string = '#f1f1f4';
  codeBlock: string = '#f9f9fb';
  codeEdge: string = '#ececf0';
  inlineCode: string = '#f1f1f4';
  separator: string = '#e3e3e8';
  statusWaiting: string = '#ae7d53';
  statusDone: string = '#5b8a74';
  statusFailed: string = '#a9605a';
  statusMerged: string = '#786ba3';
  overlay: string = '#55000000';
  shadow: string = '#00000000';

  constructor(dark: boolean) {
    if (dark) {
      this.background = '#1a1a1e';
      this.foreground = '#ededf1';
      this.foreground2 = '#b9b9c1';
      this.card = '#232327';
      this.popover = '#26262b';
      this.primary = '#c6c8ce';
      this.primaryForeground = '#17181b';
      this.secondary = '#2d2d33';
      this.muted = '#2d2d33';
      this.pillHover = '#36363d';
      this.mutedForeground = '#8b8b94';
      this.control = '#a1a1aa';
      this.border = '#333339';
      this.line2 = '#2c2c32';
      this.input = '#333339';
      this.selection = '#2f3035';
      this.destructive = '#f28b82';
      this.chatUser = '#2d2d33';
      this.chatUserForeground = '#ededf1';
      this.grouped = '#1a1a1e';
      this.cell = '#232327';
      this.cardSoft = '#232327';
      this.composer = '#2d2d33';
      this.code = '#2d2d33';
      this.codeBlock = '#1f1f23';
      this.codeEdge = '#2c2c32';
      this.inlineCode = '#2f3035';
      this.separator = '#333339';
      this.statusWaiting = '#cba887';
      this.statusDone = '#7ba791';
      this.statusFailed = '#c98a84';
      this.statusMerged = '#9e94c2';
      this.overlay = '#88000000';
      this.shadow = '#22000000';
    }
  }
}

export class Theme {
  private static readonly lightPalette: Palette = new Palette(false);
  private static readonly darkPalette: Palette = new Palette(true);

  static readonly bubbleRadius: number = 20;
  static readonly composerRadius: number = 22;
  static readonly codeRadius: number = 12;
  static readonly chipRadius: number = 14;
  static readonly gutter: number = 16;
  static readonly messageGap: number = 18;

  static palette(dark: boolean): Palette {
    return dark ? Theme.darkPalette : Theme.lightPalette;
  }
}

export function formatRelativeTime(ts: number, now: number): string {
  if (ts <= 0) {
    return '';
  }
  const diff = Math.max(0, now - ts);
  const sec = Math.floor(diff / 1000);
  if (sec < 60) {
    return 'just now';
  }
  const min = Math.floor(sec / 60);
  if (min < 60) {
    return String(min) + 'm ago';
  }
  const hour = Math.floor(min / 60);
  if (hour < 24) {
    return String(hour) + 'h ago';
  }
  const day = Math.floor(hour / 24);
  if (day < 7) {
    return String(day) + 'd ago';
  }
  const d = new Date(ts);
  const month = d.getMonth() + 1;
  const date = d.getDate();
  if (d.getFullYear() === new Date(now).getFullYear()) {
    return String(month) + '/' + String(date);
  }
  return String(d.getFullYear()) + '/' + String(month) + '/' + String(date);
}

export function formatDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) {
    return String(s) + 's';
  }
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return String(m) + 'm ' + (rem < 10 ? '0' : '') + String(rem) + 's';
}

export function formatTokens(n: number): string {
  if (n >= 1000000) {
    return (n / 1000000).toFixed(1) + 'M';
  }
  if (n >= 1000) {
    return (n / 1000).toFixed(1) + 'k';
  }
  return String(n);
}
