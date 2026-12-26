import { abilityAccessCtrl, Permissions } from '@kit.AbilityKit';
import { BusinessError } from '@kit.BasicServicesKit';
import { fileIo } from '@kit.CoreFileKit';
import { media } from '@kit.MediaKit';
import { errorMessage } from './Errors';
import { VoiceNote, VoiceWaveform } from './Models';
import { VoiceNoteFiles } from './VoiceNotes';
import { Store } from './Store';

export class VoiceRecorder {
  static readonly maxDurationMs: number = 120000;
  private static sharedInstance: VoiceRecorder | null = null;

  private listeners: Map<string, () => void> = new Map<string, () => void>();
  phase: string = 'idle';
  lastError: string | null = null;
  errorSerial: number = 0;

  private runId: number = 0;
  private recorder: media.AVRecorder | null = null;
  private file: fileIo.File | null = null;
  private filePath: string = '';
  private startedAt: number = 0;
  private levels: number[] = [];
  private latestLevel: number = 0;
  private ticker: number = -1;
  private sampling: boolean = false;
  private discardFinishing: boolean = false;

  static shared(): VoiceRecorder {
    if (VoiceRecorder.sharedInstance === null) {
      VoiceRecorder.sharedInstance = new VoiceRecorder();
    }
    return VoiceRecorder.sharedInstance;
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

  private reportError(message: string): void {
    this.lastError = message;
    this.errorSerial++;
    this.notify();
  }

  private static cleanMessage(e: Object | null | undefined, fallback: string): string {
    const msg = errorMessage(e);
    return msg.length > 0 && msg !== 'Unknown error' ? msg : fallback;
  }

  private async ensurePermission(): Promise<boolean> {
    const ctx = Store.context;
    if (ctx === null) {
      return false;
    }
    try {
      const perms: Array<Permissions> = ['ohos.permission.MICROPHONE'];
      const result = await abilityAccessCtrl.createAtManager().requestPermissionsFromUser(ctx, perms);
      if (result.authResults.length === 0) {
        return false;
      }
      return result.authResults[0] === abilityAccessCtrl.GrantStatus.PERMISSION_GRANTED;
    } catch (e) {
      return false;
    }
  }

  private stopTicker(): void {
    if (this.ticker >= 0) {
      clearTimeout(this.ticker);
      this.ticker = -1;
    }
  }

  private async disposeRecorder(
    rec: media.AVRecorder | null,
    file: fileIo.File | null,
    path: string,
    removeFile: boolean
  ): Promise<void> {
    if (rec !== null) {
      try {
        if (rec.state === 'started' || rec.state === 'paused') {
          await rec.stop();
        }
      } catch (e) {
      }
      try {
        await rec.release();
      } catch (e) {
      }
    }
    if (file !== null) {
      try {
        fileIo.closeSync(file);
      } catch (e) {
      }
    }
    if (removeFile && path.length > 0) {
      try {
        if (fileIo.accessSync(path)) {
          fileIo.unlinkSync(path);
        }
      } catch (e) {
      }
    }
  }

  private startTicker(run: number): void {
    this.stopTicker();
    const tick = (): void => {
      if (this.runId !== run || this.phase !== 'recording') {
        return;
      }
      this.sampleLevel(run, this.recorder);
      this.notify();
      this.ticker = setTimeout(tick, 50);
    };
    this.ticker = setTimeout(tick, 50);
  }

  private sampleLevel(run: number, rec: media.AVRecorder | null): void {
    if (rec === null || this.sampling) {
      return;
    }
    this.sampling = true;
    rec.getAudioCapturerMaxAmplitude().then((amp: number) => {
      this.sampling = false;
      if (this.runId !== run || this.phase !== 'recording') {
        return;
      }
      const raw = Number(amp);
      const norm = Number.isFinite(raw) ? Math.max(0, Math.min(1, raw / 32767)) : 0;
      const level = VoiceWaveform.level(norm);
      this.latestLevel = level;
      this.levels.push(level);
      if (this.levels.length > 8192) {
        this.levels.shift();
      }
    }).catch((e: Error) => {
      this.sampling = false;
    });
  }

  private onRecorderError(rec: media.AVRecorder, run: number, err: BusinessError): void {
    if (run !== this.runId || this.recorder !== rec) {
      return;
    }
    const file = this.file;
    const path = this.filePath;
    this.recorder = null;
    this.file = null;
    this.filePath = '';
    this.startedAt = 0;
    this.levels = [];
    this.latestLevel = 0;
    this.runId++;
    this.stopTicker();
    this.phase = 'idle';
    this.disposeRecorder(rec, file, path, true).catch((e: Error) => {
    });
    this.reportError(VoiceRecorder.cleanMessage(err, 'The recording stopped.'));
  }

  async start(): Promise<boolean> {
    if (this.phase !== 'idle') {
      return false;
    }
    this.lastError = null;
    const run = ++this.runId;
    this.phase = 'requesting';
    this.levels = [];
    this.latestLevel = 0;
    this.startedAt = 0;
    this.sampling = false;
    this.discardFinishing = false;
    this.notify();

    const allowed = await this.ensurePermission();
    if (this.runId !== run) {
      return false;
    }
    if (!allowed) {
      this.phase = 'idle';
      this.reportError('Microphone access is needed to record voice messages. Enable it for Alma in Settings.');
      return false;
    }
    this.phase = 'starting';
    this.notify();

    let rec: media.AVRecorder | null = null;
    let file: fileIo.File | null = null;
    let path = '';
    try {
      path = VoiceNoteFiles.newRecording();
      if (path.length === 0) {
        throw new Error('The recording couldn’t be saved.');
      }
      VoiceNoteFiles.pruneRecordings();
      file = fileIo.openSync(path, fileIo.OpenMode.READ_WRITE | fileIo.OpenMode.CREATE | fileIo.OpenMode.TRUNC);
      rec = await media.createAVRecorder();
      if (rec === null) {
        throw new Error('The recorder isn’t available.');
      }
      if (this.runId !== run) {
        await this.disposeRecorder(rec, file, path, true);
        return false;
      }
      const activeRec: media.AVRecorder = rec;
      activeRec.on('error', (err: BusinessError) => {
        this.onRecorderError(activeRec, run, err);
      });
      const profile: media.AVRecorderProfile = {
        fileFormat: media.ContainerFormatType.CFT_MPEG_4A,
        audioBitrate: 32000,
        audioChannels: 1,
        audioCodec: media.CodecMimeType.AUDIO_AAC,
        audioSampleRate: 24000
      };
      const config: media.AVRecorderConfig = {
        audioSourceType: media.AudioSourceType.AUDIO_SOURCE_TYPE_MIC,
        profile: profile,
        url: 'fd://' + String(file.fd)
      };
      await activeRec.prepare(config);
      if (this.runId !== run) {
        await this.disposeRecorder(activeRec, file, path, true);
        return false;
      }
      await activeRec.start();
      if (this.runId !== run) {
        await this.disposeRecorder(activeRec, file, path, true);
        return false;
      }
      this.recorder = activeRec;
      this.file = file;
      this.filePath = path;
      this.startedAt = Date.now();
      this.phase = 'recording';
      this.startTicker(run);
      this.notify();
      return true;
    } catch (e) {
      await this.disposeRecorder(rec, file, path, true);
      if (this.runId === run) {
        this.phase = 'idle';
        this.recorder = null;
        this.file = null;
        this.filePath = '';
        this.startedAt = 0;
        this.stopTicker();
        this.reportError(VoiceRecorder.cleanMessage(e, 'The recording couldn’t start.'));
      }
      return false;
    }
  }

  async finish(): Promise<VoiceNote | null> {
    if (this.phase !== 'recording') {
      return null;
    }
    const elapsed = Math.max(0, Date.now() - this.startedAt);
    const rec = this.recorder;
    const file = this.file;
    const path = this.filePath;
    const levels = this.levels.slice();
    const latest = this.latestLevel;
    this.discardFinishing = false;
    this.recorder = null;
    this.file = null;
    this.filePath = '';
    this.startedAt = 0;
    this.runId++;
    this.stopTicker();
    this.phase = 'finishing';
    this.notify();

    if (rec !== null) {
      try {
        await rec.stop();
      } catch (e) {
      }
      try {
        await rec.release();
      } catch (e) {
      }
    }
    if (file !== null) {
      try {
        fileIo.closeSync(file);
      } catch (e) {
      }
    }

    const size = VoiceNoteFiles.size(path);
    if (this.discardFinishing || elapsed < 200 || size <= 0) {
      this.discardFinishing = false;
      if (path.length > 0) {
        try {
          if (fileIo.accessSync(path)) {
            fileIo.unlinkSync(path);
          }
        } catch (e) {
        }
      }
      this.levels = [];
      this.latestLevel = 0;
      this.phase = 'idle';
      this.notify();
      return null;
    }
    const cleanLevels = levels.length === 0 ? (latest > 0 ? [latest] : []) : levels;
    const waveform = VoiceWaveform.downsample(cleanLevels, VoiceWaveform.maxPoints);
    const note = new VoiceNote(VoiceNoteFiles.fileUrl(path), 'audio/mp4', Math.max(0, Math.round(elapsed)), waveform);
    this.levels = [];
    this.latestLevel = 0;
    this.phase = 'idle';
    this.notify();
    return note;
  }

  cancel(): void {
    if (this.phase === 'idle') {
      return;
    }
    if (this.phase === 'finishing') {
      this.discardFinishing = true;
      return;
    }
    const rec = this.recorder;
    const file = this.file;
    const path = this.filePath;
    this.recorder = null;
    this.file = null;
    this.filePath = '';
    this.startedAt = 0;
    this.levels = [];
    this.latestLevel = 0;
    this.runId++;
    this.stopTicker();
    this.phase = 'idle';
    this.notify();
    if (rec !== null || file !== null) {
      this.disposeRecorder(rec, file, path, true).catch((e: Error) => {
      });
    }
  }

  elapsed(): number {
    if (this.phase !== 'recording' && this.phase !== 'finishing') {
      return 0;
    }
    if (this.startedAt <= 0) {
      return 0;
    }
    return Math.max(0, Math.min(VoiceRecorder.maxDurationMs, Date.now() - this.startedAt));
  }

  currentLevel(): number {
    if (this.phase !== 'recording') {
      return 0;
    }
    return this.latestLevel;
  }

  recentBars(count: number): number[] {
    const out: number[] = [];
    const start = Math.max(0, this.levels.length - count);
    for (let i = start; i < this.levels.length; i++) {
      out.push(this.levels[i]);
    }
    const result: number[] = [];
    const pad = Math.max(0, count - out.length);
    for (let i = 0; i < pad; i++) {
      result.push(0);
    }
    for (const v of out) {
      result.push(v);
    }
    return result;
  }
}
