import type { ModelMessage, UIMessage } from 'ai';
import { replyOrCitesContextText } from '../shared/lib/messageReply';
import { withSanitizedModelMessages } from './modelMessageSanitizer';
import { stripImagesForNonVisionModel } from './visionImagePolicy';

/**
 * The model messages for user messages folded into a running turn
 * (steering: the user wrote while the reply was streaming).
 *
 * They go through the same attachment pipeline as a normal send: the
 * user's files are a same-server URL (`http://localhost:23001/api/gallery/
 * cache/upload-….jpg`) until processFileParts inlines them as data — or, if
 * the file can no longer be read, replaces them with a text note. Skipping
 * it sent the localhost URL to the provider, and a remote API answered 400
 * "Error while downloading file".
 */
export interface SteeringModelMessageDeps {
    /** normalizeMessagesForConversion + rehydrateToolImagesForModel. */
    prepare(messages: UIMessage[]): Promise<UIMessage[]>;
    /** convertToModelMessages, with the turn's tools and vision input. */
    convert(messages: UIMessage[]): Promise<ModelMessage[]>;
    /** processFilePartsToText. */
    processFileParts(messages: ModelMessage[]): Promise<ModelMessage[]>;
    /** Save the steering messages' files and record their paths (recordTurnAttachments). */
    recordAttachments?(): Promise<unknown>;
}

/**
 * A steer as the running turn's queue holds it: the message as sent, led by
 * what it replies to or quotes. The saved row keeps only the metadata: a
 * later turn's history adds the note from it (compaction-view.ts).
 */
export function steerQueueEntry(id: string, message: Pick<UIMessage, 'role' | 'parts'>, metadata: Record<string, unknown> | null | undefined): UIMessage {
    const note = message.role === 'user' ? replyOrCitesContextText(metadata) : null;
    return { id, role: message.role, parts: note ? [{ type: 'text', text: note }, ...message.parts] : message.parts };
}

const hasFileParts = (m: UIMessage) => (m.parts ?? []).some(p => (p as { type?: string }).type === 'file');

export async function steeringModelMessages(
    steers: UIMessage[],
    turnVisionInput: boolean | undefined,
    deps: SteeringModelMessageDeps
): Promise<ModelMessage[]> {
    let messages = withSanitizedModelMessages(await deps.convert(await deps.prepare(steers)));
    if (deps.recordAttachments && steers.some(hasFileParts)) {
        await deps.recordAttachments().catch(e => console.warn('[attachments] record failed for steering message:', e));
    }
    messages = await deps.processFileParts(messages);
    // A model not confirmed to see images gets none (visionImagePolicy.ts),
    // as on the turn's first request.
    return stripImagesForNonVisionModel(messages, turnVisionInput);
}
