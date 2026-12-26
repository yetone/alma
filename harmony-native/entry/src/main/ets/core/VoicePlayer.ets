import { audio } from '@kit.AudioKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { fileIo } from '@kit.CoreFileKit';
import { media } from '@kit.MediaKit';
import { AlmaAPI } from './AlmaAPI';
import { VoiceNote } from './Models';
import { VoiceNoteFiles } from './VoiceNotes';

export class VoiceNotePlayer {
  private static sharedInstance: VoiceNotePlayer | null = null;

  private listeners: Map<string, () => void> = new Map<string, () => void>();
  phase: string = 'idle';
  activeURL: string = '';
  elapsedSeconds: number = 0;

  private durations: Map<string, number> = new Map<string, number>();
  private activeNote: VoiceNote | null = null;
  private player: media.AVPlayer | null = null;
  private fdFile: fileIo.File | null = null;
  private ticker: number = -1;
  private generation: number = 0;
  private startFraction: number = 0;

  static shared(): VoiceNotePlayer {
    if (VoiceNotePlayer.sharedInstance === null) {
      VoiceNotePlayer.sharedInstance = new VoiceNotePlayer();
    }
    return VoiceNotePlayer.sharedInstance;
  }

  addListener(id: string, fn: () => void): void {
    this.listeners.set(id, fn);
  }

  removeListener(id: string): void {
    this.listeners.delete(id);
  }

  private notify(): void {
    this.listeners.forEach((fn: () => void) => {
      fn();
    });
  }

  isActive(url: string): boolean {
    return url.length > 0 && this.activeURL === url;
  }

  phaseOf(note: VoiceNote): string {
    if (this.activeURL !== note.url) {
      return 'idle';
    }
    return this.phase;
  }

  durationOf(note: VoiceNote): number {
    if (note.durationMs > 0) {
      return note.durationMs / 1000;
    }
    const known = this.durations.get(note.url);
    return known === undefined ? 0 : known;
  }

  elapsedOf(note: VoiceNote): number {
    if (this.activeURL !== note.url) {
      return 0;
    }
    return this.elapsedSeconds;
  }

  progressOf(note: VoiceNote): number {
    if (this.activeURL !== note.url) {
      return 0;
    }
    let total = this.durationOf(note);
    const p = this.player;
    if (p !== null && Number.isFinite(p.duration) && p.duration > 0) {
      total = p.duration / 1000;
    }
    if (!(total > 0)) {
      return 0;
    }
    return Math.min(1, Math.max(0, this.elapsedSeconds / total));
  }

  toggle(note: VoiceNote, api: AlmaAPI | null): void {
    if (this.activeURL !== note.url) {
      this.start(note, api, 0);
      return;
    }
    if (this.phase === 'playing') {
      const p = this.player;
      if (p === null) {
        this.stop();
        return;
      }
      this.stopTicker();
      this.phase = 'paused';
      const ms = p.currentTime;
      if (Number.isFinite(ms) && ms >= 0) {
        this.elapsedSeconds = ms / 1000;
      }
      this.notify();
      const mine = this.generation;
      p.pause().catch((e: Error) => {
        this.failPlayer(mine, p);
      });
    } else if (this.phase === 'paused') {
      const p = this.player;
      if (p === null) {
        this.start(note, api, 0);
        return;
      }
      const mine = this.generation;
      this.phase = 'playing';
      this.startTicker(mine, p);
      this.notify();
      p.play().catch((e: Error) => {
        this.failPlayer(mine, p);
      });
    } else if (this.phase === 'loading') {
      this.stop();
    } else {
      this.start(note, api, 0);
    }
  }

  seek(note: VoiceNote, fraction: number, api: AlmaAPI | null): void {
    const f = Math.min(1, Math.max(0, fraction));
    const p = this.player;
    if (this.activeURL !== note.url || p === null) {
      this.start(note, api, f);
      return;
    }
    const ms = p.duration;
    const totalMs = Number.isFinite(ms) && ms > 0 ? ms : this.durationOf(note) * 1000;
    const targetMs = Math.max(0, Math.min(totalMs, f * totalMs));
    this.startFraction = f;
    this.elapsedSeconds = targetMs / 1000;
    const state = p.state;
    if (state === 'prepared' || state === 'playing' || state === 'paused' || state === 'completed') {
      try {
        p.seek(targetMs, media.SeekMode.SEEK_CLOSEST);
      } catch (e) {
      }
    }
    this.notify();
  }

  stop(): void {
    this.generation++;
    this.stopTicker();
    const p = this.player;
    const file = this.fdFile;
    const had = this.activeURL.length > 0 || this.phase !== 'idle' || p !== null;
    this.player = null;
    this.fdFile = null;
    this.activeNote = null;
    this.activeURL = '';
    this.phase = 'idle';
    this.elapsedSeconds = 0;
    this.startFraction = 0;
    if (had) {
      this.notify();
    }
    if (p !== null || file !== null) {
      this.releasePlayback(p, file).catch((e: Error) => {
      });
    }
  }

  private async releasePlayback(p: media.AVPlayer | null, file: fileIo.File | null): Promise<void> {
    if (p !== null) {
      try {
        await p.release();
      } catch (e) {
      }
    }
    if (file !== null) {
      try {
        fileIo.closeSync(file);
      } catch (e) {
      }
    }
  }

  private stopTicker(): void {
    if (this.ticker >= 0) {
      clearTimeout(this.ticker);
      this.ticker = -1;
    }
  }

  private startTicker(gen: number, p: media.AVPlayer): void {
    this.stopTicker();
    const tick = (): void => {
      if (gen !== this.generation || this.player !== p || this.phase !== 'playing') {
        return;
      }
      const ms = p.currentTime;
      if (Number.isFinite(ms) && ms >= 0) {
        this.elapsedSeconds = ms / 1000;
      }
      this.notify();
      this.ticker = setTimeout(tick, 50);
    };
    this.ticker = setTimeout(tick, 50);
  }

  private failLoad(gen: number): void {
    if (gen !== this.generation) {
      return;
    }
    this.stop();
  }

  private failPlayer(mine: number, p: media.AVPlayer): void {
    if (mine !== this.generation || this.player !== p) {
      return;
    }
    this.stop();
  }

  private start(note: VoiceNote, api: AlmaAPI | null, fraction: number): void {
    this.stop();
    const gen = ++this.generation;
    this.activeURL = note.url;
    this.activeNote = note;
    this.startFraction = Math.min(1, Math.max(0, fraction));
    this.elapsedSeconds = this.startFraction * this.durationOf(note);
    this.phase = 'loading';
    this.notify();
    this.load(gen, note, api).catch((e: Error) => {
      this.failLoad(gen);
    });
  }

  private async load(gen: number, note: VoiceNote, api: AlmaAPI | null): Promise<void> {
    let path: string | null = null;
    const local = note.localFile();
    if (local !== null) {
      if (VoiceNoteFiles.exists(local)) {
        path = local;
      }
    } else {
      const cached = VoiceNoteFiles.cachedPath(note.url, note.mediaType);
      if (cached.length > 0 && VoiceNoteFiles.exists(cached)) {
        path = cached;
      } else if (api !== null && cached.length > 0) {
        let data: Uint8Array | null = null;
        try {
          data = await api.voiceNoteData(note.url);
        } catch (e) {
          data = null;
        }
        if (gen !== this.generation) {
          return;
        }
        if (data !== null && data.length > 0 && VoiceNoteFiles.writeAtomic(cached, data)) {
          path = cached;
        }
      }
    }
    if (gen !== this.generation) {
      return;
    }
    if (path === null || !VoiceNoteFiles.exists(path)) {
      this.failLoad(gen);
      return;
    }
    await this.openPlayer(gen, note, path);
  }

  private async openPlayer(gen: number, note: VoiceNote, path: string): Promise<void> {
    let file: fileIo.File | null = null;
    let player: media.AVPlayer | null = null;
    try {
      const size = VoiceNoteFiles.size(path);
      if (size <= 0) {
        throw new Error('Empty recording');
      }
      file = fileIo.openSync(path, fileIo.OpenMode.READ_ONLY);
      player = await media.createAVPlayer();
      if (player === null) {
        throw new Error('Player unavailable');
      }
      if (gen !== this.generation) {
        await this.releasePlayback(player, file);
        return;
      }
      const activePlayer: media.AVPlayer = player;
      const activeFile: fileIo.File = file;
      this.player = activePlayer;
      this.fdFile = activeFile;
      const mine = gen;
      activePlayer.on('stateChange', (state: media.AVPlayerState, reason: media.StateChangeReason) => {
        this.onPlayerState(mine, activePlayer, state);
      });
      activePlayer.on('endOfStream', () => {
        this.failPlayer(mine, activePlayer);
      });
      activePlayer.on('error', (err: BusinessError) => {
        this.failPlayer(mine, activePlayer);
      });
      const src: media.AVFileDescriptor = { fd: activeFile.fd, offset: 0, length: size };
      activePlayer.fdSrc = src;
    } catch (e) {
      if (gen === this.generation) {
        if (this.player === player) {
          this.player = null;
          this.fdFile = null;
        }
        await this.releasePlayback(player, file);
        this.failLoad(gen);
      }
    }
  }

  private onPlayerState(mine: number, p: media.AVPlayer, state: media.AVPlayerState): void {
    if (mine !== this.generation || this.player !== p) {
      return;
    }
    if (state === 'initialized') {
      const info: audio.AudioRendererInfo = {
        usage: audio.StreamUsage.STREAM_USAGE_VOICE_MESSAGE,
        rendererFlags: 0
      };
      p.audioRendererInfo = info;
      p.prepare().catch((e: Error) => {
        this.failPlayer(mine, p);
      });
    } else if (state === 'prepared') {
      const ms = p.duration;
      const hasDuration = Number.isFinite(ms) && ms > 0;
      if (hasDuration) {
        this.durations.set(this.activeURL, ms / 1000);
      }
      const totalMs = hasDuration ? ms : this.durationOf(this.activeNote ?? new VoiceNote(this.activeURL)) * 1000;
      const targetMs = Math.max(0, Math.min(totalMs, this.startFraction * totalMs));
      if (targetMs > 0) {
        try {
          p.seek(targetMs, media.SeekMode.SEEK_CLOSEST);
        } catch (e) {
        }
      }
      p.play().then(() => {
        if (mine !== this.generation || this.player !== p) {
          return;
        }
        this.phase = 'playing';
        this.startTicker(mine, p);
        this.notify();
      }).catch((e: Error) => {
        this.failPlayer(mine, p);
      });
    } else if (state === 'completed') {
      this.failPlayer(mine, p);
    } else if (state === 'error') {
      this.failPlayer(mine, p);
    }
  }
}
