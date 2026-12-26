import { AppModel } from '../core/AppModel';
import { VoiceNote, VoiceWaveform } from '../core/Models';
import { VoiceNotePlayer } from '../core/VoicePlayer';

let nextVoiceCapsuleId: number = 1;

@Component
export struct VoiceCapsule {
  @Prop voiceUrl: string = '';
  @Prop voiceMediaType: string = 'audio/mp4';
  @Prop voiceDurationMs: number = 0;
  @Prop waveform: number[] = [];
  @Prop tint: string = '#000000';
  @Prop onTint: string = '#ffffff';
  @State tick: number = 0;

  private app: AppModel = AppModel.shared();
  private player: VoiceNotePlayer = VoiceNotePlayer.shared();
  private listenerId: string = '';
  private listener: () => void = () => {};
  private wasActive: boolean = false;

  aboutToAppear(): void {
    this.listenerId = 'voice-capsule-' + String(nextVoiceCapsuleId++);
    this.listener = () => {
      const active = this.player.isActive(this.voiceUrl);
      if (active || this.wasActive) {
        this.wasActive = active;
        this.tick = this.tick + 1;
      }
    };
    this.player.addListener(this.listenerId, this.listener);
  }

  aboutToDisappear(): void {
    this.player.removeListener(this.listenerId);
  }

  private displayNote(): VoiceNote {
    return new VoiceNote(
      this.tick >= 0 ? this.voiceUrl : '',
      this.tick >= 0 ? this.voiceMediaType : 'audio/mp4',
      this.tick >= 0 ? this.voiceDurationMs : 0,
      []
    );
  }

  private fullNote(): VoiceNote {
    return new VoiceNote(this.voiceUrl, this.voiceMediaType, this.voiceDurationMs, this.waveform);
  }

  private phase(): string {
    return this.player.phaseOf(this.displayNote());
  }

  private totalSeconds(): number {
    return this.player.durationOf(this.displayNote());
  }

  private shownSeconds(): number {
    const note = this.displayNote();
    const ph = this.player.phaseOf(note);
    return ph === 'idle' ? this.player.durationOf(note) : this.player.elapsedOf(note);
  }

  private waveformWidth(): number {
    return Math.min(168, Math.max(96, 64 + 5 * this.totalSeconds()));
  }

  private barCount(): number {
    const width = this.tick >= 0 ? this.waveformWidth() : 96;
    return Math.max(1, Math.floor((width + 2) / 4.5));
  }

  private barValues(): number[] {
    const source = this.tick >= 0 ? this.waveform : [];
    return VoiceWaveform.bars(source, this.barCount());
  }

  private barHeight(value: number): number {
    const v = Number.isFinite(value) ? Math.min(1, Math.max(0, value)) : 0;
    return Math.max(3, v * 24);
  }

  private barOpacity(index: number): number {
    const count = this.barCount();
    if (count <= 0) {
      return 0.3;
    }
    const progress = this.player.progressOf(this.displayNote());
    return progress > 0 && (index + 0.5) / count <= progress ? 1 : 0.3;
  }

  private seekTo(index: number): void {
    const count = this.barCount();
    if (count <= 0) {
      return;
    }
    const fraction = Math.min(1, Math.max(0, (index + 0.5) / count));
    this.player.seek(this.fullNote(), fraction, this.app.apiNow());
  }

  build() {
    Row({ space: 10 }) {
      Stack() {
        if (this.phase() === 'loading') {
          LoadingProgress()
            .width(16)
            .height(16)
            .color(this.onTint)
        } else if (this.phase() === 'playing') {
          Row({ space: 3 }) {
            Column()
              .width(3)
              .height(13)
              .borderRadius(1.5)
              .backgroundColor(this.onTint)
            Column()
              .width(3)
              .height(13)
              .borderRadius(1.5)
              .backgroundColor(this.onTint)
          }
        } else {
          Polygon({ width: 12, height: 14 })
            .points([[0, 0], [12, 7], [0, 14]])
            .fill(this.onTint)
            .margin({ left: 2 })
        }
      }
      .width(36)
      .height(36)
      .borderRadius(18)
      .backgroundColor(this.tint)
      .onClick(() => {
        this.player.toggle(this.fullNote(), this.app.apiNow());
      })

      Row() {
        ForEach(this.barValues(), (h: number, i: number) => {
          Row() {
            Column()
              .width(2.5)
              .height(this.barHeight(h))
              .borderRadius(1.25)
              .backgroundColor(this.tint)
              .opacity(this.barOpacity(i))
          }
          .width(4.5)
          .height(24)
          .justifyContent(FlexAlign.Center)
          .onClick(() => {
            this.seekTo(i);
          })
        }, (h: number, i: number) => String(i) + ':' + String(h))
      }
      .height(24)
      .width(this.waveformWidth())
      .alignItems(VerticalAlign.Center)

      Text(VoiceNote.clock(this.shownSeconds()))
        .fontSize(12)
        .fontColor(this.tint)
        .opacity(0.7)
        .maxLines(1)
    }
  }
}
