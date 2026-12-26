import { pasteboard } from '@kit.BasicServicesKit';
import { AppModel } from '../core/AppModel';
import { J } from '../core/Json';
import { ChatMessage, MessageReaction, MessageRole, Part, PartKind, VoiceNote } from '../core/Models';
import { ThreadModel } from '../core/ThreadModel';
import { FileCard, isImageAttachment } from './FileCard';
import { MarkdownText } from './MarkdownText';
import { RemoteImage } from './RemoteImage';
import { formatDuration, Palette, Theme } from './Theme';
import { VoiceCapsule } from './VoiceCapsule';

@Observed
export class MessageRowState {
  key: string = '';
  message: ChatMessage = new ChatMessage();
  dark: boolean = false;
  streaming: boolean = false;
  sig: string = '';
  rev: number = 0;

  constructor(key: string, message: ChatMessage, dark: boolean) {
    this.key = key;
    this.message = message;
    this.dark = dark;
  }
}

function clip(text: string, max: number): string {
  const t = text.trim();
  if (t.length <= max) {
    return t;
  }
  return t.substring(0, max) + '…';
}

function jsonPreview(value: J): string {
  if (value.isNull()) {
    return '';
  }
  return clip(value.text(), 240);
}

@Component
export struct MessageRow {
  @ObjectLink state: MessageRowState;
  model: ThreadModel | null = null;
  @State showReasoning: boolean = false;
  @State toolsOpen: boolean = false;
  @State showReactions: boolean = false;

  private p(): Palette {
    return Theme.palette(this.state.dark);
  }

  private msg(): ChatMessage {
    // Reading rev subscribes this row to in-place streaming updates.
    return this.state.rev < 0 ? new ChatMessage() : this.state.message;
  }

  private isUser(): boolean {
    return this.msg().role === MessageRole.USER;
  }

  private isCompactionIndicator(): boolean {
    return this.msg().metadata.isCompactionIndicator;
  }

  private isCompactionSummary(): boolean {
    return this.msg().metadata.isCompactionSummary;
  }

  private isSystem(): boolean {
    return this.msg().role === MessageRole.SYSTEM;
  }

  private replyLabel(): string {
    const r = this.msg().metadata.replyTo;
    if (r === null) {
      return '';
    }
    const who = r.role === MessageRole.USER ? 'You' : 'Alma';
    return who + ': ' + r.excerpt;
  }

  private citeText(): string {
    const c = this.msg().metadata.cite;
    return c === null ? '' : c.text;
  }

  private compactionTitle(): string {
    const meta = this.msg().metadata;
    if (meta.compactedMessageCount !== null) {
      return 'Context compacted · ' + String(meta.compactedMessageCount) + ' messages';
    }
    return 'Context compacted';
  }

  private compactionBody(): string {
    const meta = this.msg().metadata;
    if (meta.compactionSummary !== null && meta.compactionSummary.length > 0) {
      return meta.compactionSummary;
    }
    return this.msg().plainText();
  }

  private voiceNote(): VoiceNote | null {
    return VoiceNote.parse(this.msg().metadata.raw.get('voice'));
  }

  private voiceUrl(): string {
    const v = this.voiceNote();
    return v === null ? '' : v.url;
  }

  private voiceMediaType(): string {
    const v = this.voiceNote();
    return v === null ? 'audio/mp4' : v.mediaType;
  }

  private voiceDurationMs(): number {
    const v = this.voiceNote();
    return v === null ? 0 : v.durationMs;
  }

  private voiceWaveform(): number[] {
    const v = this.voiceNote();
    return v === null ? [] : v.waveform;
  }

  private toolSummary(part: Part): string {
    if (part.errorText !== null && part.errorText.trim().length > 0) {
      return clip(part.errorText, 600);
    }
    const c = part.completionResult();
    if (c !== null && c.trim().length > 0) {
      return c;
    }
    if (part.streamingOutput !== null) {
      const combined = (part.streamingOutput.stdout + part.streamingOutput.stderr).trim();
      if (combined.length > 0) {
        return clip(combined, 600);
      }
    }
    if (!part.output.isNull()) {
      const out = jsonPreview(part.output);
      if (out.length > 0) {
        return out;
      }
    }
    if (!part.input.isNull()) {
      return jsonPreview(part.input);
    }
    return '';
  }

  private partKey(p: Part, index: number): string {
    return String(index) + ':' + p.kind + ':' + p.id();
  }

  private isImagePart(p: Part): boolean {
    return isImageAttachment(p.filename, p.mediaType, p.url);
  }

  private openImage(url: string): void {
    AppModel.shared().openLightbox(url);
  }

  private isUnsent(): boolean {
    const m = this.model;
    if (m === null) {
      return false;
    }
    const id = m.unsentId();
    return id !== null && id === this.msg().id;
  }

  private copyText(): void {
    const text = this.msg().plainText();
    if (text.length === 0) {
      return;
    }
    try {
      const data = pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, text);
      pasteboard.getSystemPasteboard().setData(data).catch((e: Error) => {
      });
    } catch (e) {
    }
  }

  private reply(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.beginReply(this.msg(), this.msg().plainText());
  }

  private edit(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.beginEdit(this.msg());
  }

  private retryMessage(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    if (this.isUser()) {
      m.retryAfterUser(this.msg().id).catch((e: Error) => {
      });
    } else {
      m.retry(this.msg().id).catch((e: Error) => {
      });
    }
  }

  private toggleReaction(emoji: string): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.toggleReaction(this.msg().id, emoji).catch((e: Error) => {
    });
  }

  private switchVersion(direction: string): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    m.switchVersion(this.msg().id, direction).catch((e: Error) => {
    });
  }

  private confirmDelete(): void {
    const m = this.model;
    if (m === null) {
      return;
    }
    AlertDialog.show({
      title: 'Delete message?',
      message: 'This removes the message from the chat on your computer too.',
      primaryButton: {
        value: 'Cancel',
        action: () => {
        }
      },
      secondaryButton: {
        value: 'Delete',
        fontColor: this.p().destructive,
        action: () => {
          m.deleteMessage(this.msg()).catch((e: Error) => {
          });
        }
      }
    });
  }

  private versionCount(): number {
    return this.msg().metadata.versionCount ?? 1;
  }

  private versionIndex(): number {
    return (this.msg().metadata.versionIndex ?? 0) + 1;
  }

  build() {
    Column({ space: 6 }) {
      if (!this.isCompactionSummary() && !this.isSystem()) {
        if (this.isCompactionIndicator()) {
          Column() {
            Text(this.compactionTitle())
              .fontSize(12)
              .fontWeight(FontWeight.Medium)
              .fontColor(this.p().mutedForeground)
              .width('100%')
            if (this.compactionBody().length > 0) {
              Text(clip(this.compactionBody(), 500))
                .fontSize(12)
                .fontColor(this.p().mutedForeground)
                .maxLines(4)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .margin({ top: 4 })
            }
          }
          .width('100%')
          .padding(10)
          .backgroundColor(this.p().code)
          .borderRadius(12)
        } else {
        if (this.msg().metadata.replyTo !== null) {
          Column() {
            Text(this.replyLabel())
              .fontSize(12)
              .fontColor(this.p().mutedForeground)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
            if (this.citeText().length > 0) {
              Text(clip(this.citeText(), 500))
                .fontSize(12)
                .fontColor(this.p().foreground2)
                .maxLines(3)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
                .width('100%')
                .margin({ top: 3 })
            }
          }
          .width('100%')
          .padding({ left: 10, top: 6, bottom: 6, right: 10 })
          .border({ width: { left: 3 }, color: this.p().primary })
          .backgroundColor(this.p().code)
          .borderRadius(8)
          .alignItems(HorizontalAlign.Start)
        }

        if (this.isUser()) {
          Column({ space: 6 }) {
            if (this.voiceNote() !== null) {
              VoiceCapsule({
                voiceUrl: this.voiceUrl(),
                voiceMediaType: this.voiceMediaType(),
                voiceDurationMs: this.voiceDurationMs(),
                waveform: this.voiceWaveform(),
                tint: this.p().chatUserForeground,
                onTint: this.p().chatUser
              })
            }
            ForEach(this.msg().parts, (p: Part, index: number) => {
              if (p.kind === PartKind.TEXT && p.text.length > 0) {
                MarkdownText({
                  markdown: p.text,
                  dark: this.state.dark,
                  textColor: this.p().chatUserForeground,
                  fontSize: 16
                })
              } else if (p.kind === PartKind.FILE) {
                if (p.url !== null && p.url.length > 0 && this.isImagePart(p)) {
                  RemoteImage({
                    url: p.url,
                    dark: this.state.dark,
                    maxHeight: 220,
                    maxWidth: 220,
                    radius: 12,
                    onOpen: (url: string) => {
                      this.openImage(url);
                    }
                  })
                } else {
                  FileCard({
                    url: p.url ?? '',
                    filename: p.filename ?? '',
                    mediaType: p.mediaType ?? '',
                    dark: this.state.dark
                  })
                }
              }
            }, (p: Part, index: number) => this.partKey(p, index))
            if (this.msg().isOptimistic()) {
              Text(this.isUnsent() ? 'Not delivered' : 'Sending…')
                .fontSize(11)
                .fontColor(this.isUnsent() ? this.p().destructive : this.p().mutedForeground)
            }
          }
          .alignItems(HorizontalAlign.Start)
          .constraintSize({ maxWidth: '86%' })
          .padding({ left: 14, right: 14, top: 10, bottom: 10 })
          .backgroundColor(this.p().chatUser)
          .borderRadius(Theme.bubbleRadius)
        } else {
          Column({ space: 8 }) {
            if (this.voiceNote() !== null) {
              VoiceCapsule({
                voiceUrl: this.voiceUrl(),
                voiceMediaType: this.voiceMediaType(),
                voiceDurationMs: this.voiceDurationMs(),
                waveform: this.voiceWaveform(),
                tint: this.p().primary,
                onTint: this.p().primaryForeground
              })
            }
            ForEach(this.msg().parts, (p: Part, index: number) => {
              if (p.kind === PartKind.TEXT) {
                if (p.text.length > 0) {
                  MarkdownText({
                    markdown: p.text,
                    dark: this.state.dark,
                    textColor: this.p().foreground,
                    fontSize: 16
                  })
                }
              } else if (p.kind === PartKind.REASONING) {
                Column({ space: 4 }) {
                  Row() {
                    Text('Thinking')
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.p().mutedForeground)
                    if (p.reasoningDuration !== null) {
                      Text(' · ' + formatDuration(p.reasoningDuration))
                        .fontSize(12)
                        .fontColor(this.p().mutedForeground)
                    }
                    if (!p.isDone()) {
                      Text(' · in progress')
                        .fontSize(11)
                        .fontColor(this.p().statusWaiting)
                    }
                    Text(this.showReasoning ? '▾' : '▸')
                      .fontSize(11)
                      .fontColor(this.p().mutedForeground)
                      .margin({ left: 6 })
                  }
                  .width('100%')
                  .onClick(() => {
                    this.showReasoning = !this.showReasoning;
                  })
                  if (this.showReasoning || !p.isDone()) {
                    if (p.text.length > 0) {
                      MarkdownText({
                        markdown: p.text,
                        dark: this.state.dark,
                        textColor: this.p().mutedForeground,
                        fontSize: 13
                      })
                    } else {
                      Text('Thinking…')
                        .fontSize(12)
                        .fontColor(this.p().mutedForeground)
                    }
                  }
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding({ left: 10, top: 8, bottom: 8, right: 10 })
                .backgroundColor(this.p().code)
                .borderRadius(10)
              } else if (p.kind === PartKind.TOOL) {
                Column({ space: 4 }) {
                  Row() {
                    Text(p.toolName ?? 'tool')
                      .fontSize(12)
                      .fontWeight(FontWeight.Medium)
                      .fontColor(this.p().foreground)
                      .maxLines(1)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    if (p.errorText !== null && p.errorText.length > 0) {
                      Text('failed')
                        .fontSize(11)
                        .fontColor(this.p().statusFailed)
                    } else if (!p.isDone()) {
                      Text('running')
                        .fontSize(11)
                        .fontColor(this.p().statusWaiting)
                    } else {
                      Text('done')
                        .fontSize(11)
                        .fontColor(this.p().statusDone)
                    }
                    Text(this.toolsOpen ? '▾' : '▸')
                      .fontSize(11)
                      .fontColor(this.p().mutedForeground)
                      .margin({ left: 6 })
                  }
                  .width('100%')
                  .onClick(() => {
                    this.toolsOpen = !this.toolsOpen;
                  })
                  if (p.isCompletion() && p.completionResult() !== null) {
                    MarkdownText({
                      markdown: p.completionResult() ?? '',
                      dark: this.state.dark,
                      textColor: this.p().foreground,
                      fontSize: 15
                    })
                  } else if (this.toolSummary(p).length > 0) {
                    Text(this.toolsOpen ? this.toolSummary(p) : clip(this.toolSummary(p), 160))
                      .fontSize(12)
                      .lineHeight(17)
                      .fontColor(p.errorText !== null && p.errorText.length > 0 ? this.p().statusFailed : this.p().foreground2)
                      .maxLines(this.toolsOpen ? 40 : 2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                      .width('100%')
                      .copyOption(CopyOptions.LocalDevice)
                  }
                  if (this.toolsOpen) {
                    if (!p.input.isNull()) {
                      Text('Input: ' + clip(p.input.text(), 1200))
                        .fontSize(11)
                        .lineHeight(16)
                        .fontFamily('monospace')
                        .fontColor(this.p().mutedForeground)
                        .width('100%')
                        .copyOption(CopyOptions.LocalDevice)
                    }
                    if (!p.output.isNull()) {
                      Text('Output: ' + clip(p.output.text(), 1200))
                        .fontSize(11)
                        .lineHeight(16)
                        .fontFamily('monospace')
                        .fontColor(this.p().mutedForeground)
                        .width('100%')
                        .copyOption(CopyOptions.LocalDevice)
                    }
                  }
                }
                .width('100%')
                .alignItems(HorizontalAlign.Start)
                .padding({ left: 10, right: 10, top: 8, bottom: 8 })
                .backgroundColor(this.p().codeBlock)
                .border({ width: 1, color: this.p().codeEdge })
                .borderRadius(Theme.codeRadius)
              } else if (p.kind === PartKind.FILE) {
                if (p.url !== null && p.url.length > 0 && this.isImagePart(p)) {
                  RemoteImage({
                    url: p.url,
                    dark: this.state.dark,
                    maxHeight: 260,
                    maxWidth: 300,
                    radius: 14,
                    onOpen: (url: string) => {
                      this.openImage(url);
                    }
                  })
                } else {
                  FileCard({
                    url: p.url ?? '',
                    filename: p.filename ?? '',
                    mediaType: p.mediaType ?? '',
                    dark: this.state.dark
                  })
                }
              } else if (p.kind === PartKind.OTHER && p.otherType.length > 0) {
                Text(p.otherType)
                  .fontSize(11)
                  .fontColor(this.p().mutedForeground)
              }
            }, (p: Part, index: number) => this.partKey(p, index))
            if (this.msg().parts.length === 0 && this.state.streaming) {
              Text('Alma is thinking…')
                .fontSize(13)
                .fontColor(this.p().mutedForeground)
            }
            if (this.msg().metadata.reactions.length > 0) {
              Row({ space: 6 }) {
                ForEach(this.msg().metadata.reactions, (r: MessageReaction) => {
                  Button(r.emoji)
                    .fontSize(13)
                    .backgroundColor(this.p().secondary)
                    .height(28)
                    .borderRadius(14)
                    .padding({ left: 8, right: 8 })
                    .onClick(() => {
                      this.toggleReaction(r.emoji);
                    })
                }, (r: MessageReaction) => r.emoji)
              }
              .width('100%')
            }
            if (this.showReactions) {
              Row({ space: 4 }) {
                ForEach(MessageReaction.quick, (emoji: string) => {
                  Button(emoji)
                    .fontSize(15)
                    .backgroundColor(this.p().secondary)
                    .height(32)
                    .width(38)
                    .borderRadius(16)
                    .onClick(() => {
                      this.showReactions = false;
                      this.toggleReaction(emoji);
                    })
                }, (emoji: string, index: number) => String(index) + emoji)
              }
              .width('100%')
            }
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }

        if (this.versionCount() > 1) {
          Row({ space: 2 }) {
            Button('‹')
              .fontSize(15)
              .fontColor(this.versionIndex() > 1 ? this.p().foreground2 : this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .width(30)
              .height(26)
              .enabled(this.versionIndex() > 1 && !this.state.streaming)
              .onClick(() => {
                this.switchVersion('prev');
              })
            Text(String(this.versionIndex()) + '/' + String(this.versionCount()))
              .fontSize(11)
              .fontColor(this.p().mutedForeground)
            Button('›')
              .fontSize(15)
              .fontColor(this.versionIndex() < this.versionCount() ? this.p().foreground2 : this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .width(30)
              .height(26)
              .enabled(this.versionIndex() < this.versionCount() && !this.state.streaming)
              .onClick(() => {
                this.switchVersion('next');
              })
          }
        }

        Row({ space: 2 }) {
          Button('Copy')
            .fontSize(11)
            .fontColor(this.p().mutedForeground)
            .backgroundColor(Color.Transparent)
            .height(26)
            .onClick(() => {
              this.copyText();
            })
          if (!this.msg().isOptimistic()) {
            Button('Reply')
              .fontSize(11)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(26)
              .onClick(() => {
                this.reply();
              })
            if (this.isUser()) {
              Button('Edit')
                .fontSize(11)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(26)
                .onClick(() => {
                  this.edit();
                })
              Button('Retry')
                .fontSize(11)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(26)
                .onClick(() => {
                  this.retryMessage();
                })
            } else {
              Button('Retry')
                .fontSize(11)
                .fontColor(this.p().mutedForeground)
                .backgroundColor(Color.Transparent)
                .height(26)
                .enabled(!this.state.streaming)
                .onClick(() => {
                  this.retryMessage();
                })
            }
            Button('☺')
              .fontSize(13)
              .fontColor(this.p().mutedForeground)
              .backgroundColor(Color.Transparent)
              .height(26)
              .onClick(() => {
                this.showReactions = !this.showReactions;
              })
            Button('Delete')
              .fontSize(11)
              .fontColor(this.p().destructive)
              .backgroundColor(Color.Transparent)
              .height(26)
              .enabled(!this.state.streaming)
              .onClick(() => {
                this.confirmDelete();
              })
          }
        }
          .width('100%')
        }
      }
    }
    .width('100%')
    .alignItems(this.isUser() ? HorizontalAlign.End : HorizontalAlign.Start)
    .padding({ left: 16, right: 16, top: 8, bottom: 8 })
  }
}
