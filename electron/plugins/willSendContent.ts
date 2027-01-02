import type { UIMessage } from 'ai';

export function applyWillSendContent(parts: UIMessage['parts'], original: string, content?: string): UIMessage['parts'] {
    if (!content || content === original) return parts;
    const first = parts.findIndex(part => part.type === 'text');
    if (first < 0) return parts;
    const last = parts.findLastIndex(part => part.type === 'text');
    const offset = content.indexOf(original);
    const wrapped = first !== last && original.length > 0 && offset >= 0 && offset === content.lastIndexOf(original);

    return parts.map((part, index) => {
        if (part.type !== 'text') return part;
        if (wrapped) {
            if (index === first) return { ...part, text: content.slice(0, offset) + part.text };
            if (index === last) return { ...part, text: part.text + content.slice(offset + original.length) };
            return part;
        }
        // A whole replacement has no per-part boundaries. Keep the slots (including
        // attachments and metadata), but send the replacement in just the first text slot.
        return { ...part, text: index === first ? content : '' };
    });
}
