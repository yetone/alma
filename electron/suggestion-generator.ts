/**
 * Quick Reply Suggestion Extractor
 *
 * Analyzes AI responses to detect when the AI is asking the user to make a choice,
 * and extracts the options as clickable suggestions.
 *
 * Uses the tool model (fast LLM) to intelligently analyze responses for better accuracy.
 */

import { UIMessage, generateText } from 'ai';
import { getEffectiveToolModel } from './tool-model';
import { parseModelString } from './model-utils';
import { getAIModelByProviderId } from './ai-model';

// Maximum number of suggestions to extract
const MAX_SUGGESTIONS = 5;

// Maximum length for each suggestion (characters)
const MAX_SUGGESTION_LENGTH = 80;

const CHOICE_PROMPT_REGEX =
    /\b(which|choose|select|prefer|pick|would you like|would you prefer|do you want|shall i|please choose|please pick)\b|请选择|请选|你选|选择|选哪个|选哪一个|哪(个|一种|一项)|要哪个|要不要|二选一|请确认选择/i;
const EXPLICIT_BINARY_REGEX =
    /\(\s*yes\s*\/\s*no\s*\)|\byes\s*\/\s*no\b|\byes\s+or\s+no\b|(?:是|要)\s*[/／]\s*否|继续\s*[/／]\s*(?:取消|停止|放弃)|\bcontinue\s*(?:\/|or)\s*(?:cancel|stop)\b|[""]?[^""\n,，]{2,30}[""]?\s*(?:还是|或者|or)\s*[""]?[^""\n,，]{2,30}[""]?\s*[?？]/i;

function normalizeForComparison(text: string): string {
    return text.toLowerCase().replace(/[\s\p{P}\p{S}]+/gu, '');
}

function sanitizeAndValidateSuggestions(sourceText: string, rawSuggestions: unknown[]): string[] {
    const normalizedSource = normalizeForComparison(sourceText);
    const seen = new Set<string>();
    const output: string[] = [];

    for (const item of rawSuggestions) {
        if (typeof item !== 'string') continue;
        const candidate = item.trim();
        if (!candidate) continue;
        if (candidate.length > MAX_SUGGESTION_LENGTH) continue;
        if (looksLikeCode(candidate)) continue;

        // Keep suggestions grounded in the original assistant text.
        const normalizedCandidate = normalizeForComparison(candidate);
        if (!normalizedCandidate || !normalizedSource.includes(normalizedCandidate)) continue;

        const dedupeKey = candidate.toLowerCase();
        if (seen.has(dedupeKey)) continue;
        seen.add(dedupeKey);
        output.push(candidate);

        if (output.length >= MAX_SUGGESTIONS) break;
    }

    return output.length >= 2 ? output : [];
}

function shouldAttemptSuggestionAnalysis(text: string): boolean {
    const segment = getLastSegment(text);
    if (!segment || segment.trim().length < 20) return false;

    const hasExplicitBinary = EXPLICIT_BINARY_REGEX.test(segment);
    const hasChoicePrompt = CHOICE_PROMPT_REGEX.test(segment);

    if (hasExplicitBinary) return true;

    const hasListedOptions = extractNumberedList(segment).length >= 2 || extractLetteredList(segment).length >= 2 || extractRawBulletItems(segment).length >= 2;

    return hasListedOptions && hasChoicePrompt;
}

/**
 * Generate suggestions using the tool model (AI-based analysis)
 * This provides more accurate suggestions than pattern matching
 */
export async function generateSuggestionsWithToolModel(assistantMessage: UIMessage): Promise<string[]> {
    if (assistantMessage.role !== 'assistant') {
        return [];
    }

    const parts = assistantMessage.parts || [];

    // Get text content
    const textContent = parts
        .filter((part): part is { type: 'text'; text: string } => part.type === 'text')
        .map(part => part.text)
        .join('\n');

    if (textContent.length < 20) {
        return [];
    }

    // Get tool model
    const toolModelResult = await getEffectiveToolModel();
    const toolModelString = toolModelResult.model;

    if (!toolModelString) {
        console.log('[Suggestions] No tool model configured, skipping suggestions');
        return [];
    }

    const parsedModel = parseModelString(toolModelString);
    if (!parsedModel) {
        console.log('[Suggestions] Invalid tool model format, skipping suggestions');
        return [];
    }

    const { providerId, modelId } = parsedModel;

    // Get AI model
    const aiModel = await getAIModelByProviderId(providerId, modelId, { minimalReasoning: true });
    if (!aiModel) {
        console.log('[Suggestions] Tool model provider not available, skipping suggestions');
        return [];
    }

    try {
        // Only analyze the last portion of the message for efficiency
        const lastPart = textContent.slice(-2000);

        const systemPrompt = `You are a quick reply suggestion analyzer. Analyze AI assistant responses and extract clickable quick-reply options ONLY when the AI presents **explicit, enumerated choices** for the user to pick from.

CRITICAL RULE: The AI response must contain **concrete options listed out** for the user to select. A question alone is NEVER enough — there must be clearly stated options/choices in the text.

Generate suggestions ONLY when ALL of these conditions are met:
1. The AI explicitly lists out 2 or more **specific, concrete options** (numbered, lettered, bulleted, or inline with "or"/"还是")
2. The AI asks the user to **pick/choose** among those listed options
3. The options are **actionable choices** that determine what the AI does next

Examples that SHOULD produce suggestions:
- "I can: 1. Add tests 2. Fix the bug. Which would you prefer?" → {"suggestions": ["Add tests", "Fix the bug"]}
- "Should I use approach A or approach B?" → {"suggestions": ["Approach A", "Approach B"]}
- "Do you want me to proceed with the changes? (yes/no)" → {"suggestions": ["Yes", "No"]}

Examples that should return EMPTY (no suggestions):
- "What do you think?" → {} (question without listed options)
- "Does that make sense?" → {} (rhetorical/conversational question)
- "Do you have any questions?" → {} (open-ended question)
- "Is there anything else I can help with?" → {} (open-ended offer)
- "What would you like to do next?" → {} (open-ended, no options listed)
- "How does this look?" → {} (feedback question, no choices listed)
- "Shall I explain further?" → {} (question but no explicit choices listed — do NOT infer yes/no)
- "Would you like me to help with that?" → {} (no explicit choices)
- "Have you tried restarting?" → {} (diagnostic question)
- "Does that work?" → {} (conversational check-in)
- "What do you think?" → {} (asking for opinion, no options)
- "Want me to explain?" → {} (question without listed choices)
- "Here's what I found: 1. File A 2. File B 3. File C" → {} (informational list, not asking to choose)
- "I've completed the task. Let me know if you need anything else." → {} (task done)

KEY DISTINCTION: A yes/no question like "Should I proceed?" does NOT get suggestions UNLESS the response explicitly frames it as a binary choice (e.g., "yes/no", "是/否"). Do NOT infer yes/no options from ordinary questions. The choices must be **written out** in the text.

Rules for suggestions:
- Max 80 characters per suggestion
- 2-5 suggestions maximum
- Use the exact choice text from the AI response

Return JSON: {"suggestions": [...]} or {"suggestions": []}`;

        const prompt = `Analyze this AI assistant response and extract quick reply suggestions:

"""
${lastPart}
"""

Return JSON with suggestions array:`;

        const result = await generateText({
            model: aiModel,
            instructions: systemPrompt,
            prompt,
        });

        // Parse the response
        const responseText = result.text.trim();
        let parsed: { suggestions?: string[] };

        try {
            const jsonMatch = responseText.match(/\{[\s\S]*\}/);
            if (jsonMatch) {
                parsed = JSON.parse(jsonMatch[0]);
            } else {
                parsed = JSON.parse(responseText);
            }
        } catch {
            console.warn('[Suggestions] Failed to parse AI response:', responseText);
            return [];
        }

        const suggestions = sanitizeAndValidateSuggestions(lastPart, parsed.suggestions || []);

        console.log(`[Suggestions] AI-generated ${suggestions.length} suggestions`);
        return suggestions;
    } catch (error) {
        console.error('[Suggestions] AI analysis failed:', error);
        return [];
    }
}

/**
 * Extract quick reply suggestions from an AI response.
 * Detects patterns like:
 * - Numbered lists: "1. Option A\n2. Option B"
 * - Lettered lists: "a) Option A\nb) Option B"
 * - Bullet lists with choices: "- Option A\n- Option B"
 * - Binary questions: "是 or 否", "yes or no"
 * - Choice patterns: "A 还是 B", "X or Y"
 */
export function extractSuggestionsFromResponse(assistantMessage: UIMessage): string[] {
    if (assistantMessage.role !== 'assistant') {
        return [];
    }

    const parts = assistantMessage.parts || [];

    // Get text content
    const textContent = parts
        .filter((part): part is { type: 'text'; text: string } => part.type === 'text')
        .map(part => part.text)
        .join('\n');

    if (textContent.length < 20) {
        return [];
    }

    if (!shouldAttemptSuggestionAnalysis(textContent)) {
        return [];
    }

    // Only analyze the last segment of the message (split by double newlines)
    const lastSegment = getLastSegment(textContent);

    // If the last segment ends with a standalone question (not a choice question), skip
    if (endsWithStandaloneQuestion(lastSegment)) {
        return [];
    }

    // Try different extraction strategies on the last segment only
    let suggestions: string[] = [];

    // Strategy 1: Numbered list (1. 2. 3. or 1) 2) 3))
    suggestions = extractNumberedList(lastSegment);
    if (suggestions.length >= 2) {
        return suggestions.slice(0, MAX_SUGGESTIONS);
    }

    // Strategy 2: Lettered list (a. b. c. or a) b) c) or A. B. C.)
    suggestions = extractLetteredList(lastSegment);
    if (suggestions.length >= 2) {
        return suggestions.slice(0, MAX_SUGGESTIONS);
    }

    // Strategy 3: Bullet list at the end (likely choices)
    suggestions = extractBulletChoices(lastSegment);
    if (suggestions.length >= 2) {
        return suggestions.slice(0, MAX_SUGGESTIONS);
    }

    // Strategy 4: Binary choice in question (是/否, yes/no, A还是B)
    suggestions = extractBinaryChoice(lastSegment);
    if (suggestions.length >= 2) {
        return suggestions.slice(0, MAX_SUGGESTIONS);
    }

    return [];
}

/**
 * Get the last meaningful segment of text (separated by double newlines)
 * This ensures we only parse options that are at the end of the response
 */
function getLastSegment(text: string): string {
    // Split by double newlines (paragraph breaks)
    const segments = text.split(/\n\s*\n/).filter(s => s.trim().length > 0);

    if (segments.length === 0) {
        return text;
    }

    // Return the last segment, but include a bit more context if it's very short
    // (the last segment might just be a single line)
    if (segments.length >= 2 && segments[segments.length - 1].trim().length < 50) {
        // Include the last two segments for better context
        return segments.slice(-2).join('\n\n');
    }

    return segments[segments.length - 1];
}

/**
 * Check if the segment ends with a standalone question (not a choice question)
 * A standalone question is one that doesn't contain options/choices
 */
function endsWithStandaloneQuestion(text: string): boolean {
    const trimmed = text.trim();

    // Must end with a question mark
    if (!/[?？]$/.test(trimmed)) {
        return false;
    }

    // Check if this segment contains any list patterns (numbered, lettered, bullet)
    const hasNumberedList = /^\d+[.)\uff09\u3001]\s*.+$/m.test(trimmed);
    const hasLetteredList = /^[a-zA-Z][.)\uff09]\s*.+$/m.test(trimmed);
    const hasBulletList = /^[-*•]\s+.+$/m.test(trimmed);

    // Check for binary choice patterns embedded in the question
    const hasBinaryChoice =
        /[是要]\s*[/／或]\s*否/.test(trimmed) ||
        /\b(yes)\s*[/or]+\s*(no)\b/i.test(trimmed) ||
        /继续\s*[/／或还是]\s*(取消|停止|放弃)/.test(trimmed) ||
        /\b(continue)\s*[/or]+\s*(cancel|stop)\b/i.test(trimmed) ||
        /["""]?[^"""\n,，]{2,30}["""]?\s*(?:还是|或者|or)\s*["""]?[^"""\n,，]{2,30}["""]?\s*[?？]/i.test(trimmed);

    // If no choice patterns found but ends with question, it's a standalone question
    return !hasNumberedList && !hasLetteredList && !hasBulletList && !hasBinaryChoice;
}

/**
 * Extract numbered list items (1. xxx, 2. xxx or 1) xxx, 2) xxx)
 */
function extractNumberedList(text: string): string[] {
    const lines = text.split('\n');
    const suggestions: string[] = [];

    // Look for patterns like "1. ", "1) ", "1、" at the start of lines
    const numberedPattern = /^(\d+)[.)\uff09\u3001]\s*(.+)$/;

    for (const line of lines) {
        const trimmed = line.trim();
        const match = trimmed.match(numberedPattern);
        if (match) {
            const content = match[2].trim();
            // Skip if it's too long or looks like a code/path
            if (content.length > 0 && content.length <= MAX_SUGGESTION_LENGTH && !looksLikeCode(content)) {
                suggestions.push(content);
            }
        } else if (suggestions.length > 0) {
            // Stop if we hit a non-numbered line after finding some
            // (only if the gap is significant)
            if (trimmed.length > 0 && !trimmed.match(/^\s/)) {
                break;
            }
        }
    }

    return suggestions;
}

/**
 * Extract lettered list items (a. xxx, a) xxx, A. xxx)
 */
function extractLetteredList(text: string): string[] {
    const lines = text.split('\n');
    const suggestions: string[] = [];

    // Look for patterns like "a. ", "a) ", "A. ", "A) "
    const letteredPattern = /^([a-zA-Z])[.)\uff09]\s*(.+)$/;

    for (const line of lines) {
        const trimmed = line.trim();
        const match = trimmed.match(letteredPattern);
        if (match) {
            const content = match[2].trim();
            if (content.length > 0 && content.length <= MAX_SUGGESTION_LENGTH && !looksLikeCode(content)) {
                suggestions.push(content);
            }
        } else if (suggestions.length > 0 && trimmed.length > 0 && !trimmed.match(/^\s/)) {
            break;
        }
    }

    return suggestions;
}

/**
 * Extract bullet list choices (- xxx or * xxx) near the end of the response
 * Parses from the END of the text to find the LAST bullet list (closest to the end)
 */
function extractBulletChoices(text: string): string[] {
    const suggestions = extractRawBulletItems(text);

    // Only return if these look like actionable choices (not just a regular list)
    // Check if the text before the bullets suggests a choice
    const textBeforeBullets = text.substring(0, text.lastIndexOf(suggestions[0] || ''));
    if (suggestions.length >= 2 && looksLikeChoiceContext(textBeforeBullets)) {
        return suggestions;
    }

    return [];
}

function extractRawBulletItems(text: string): string[] {
    const lines = text.split('\n');
    const lastLines = lines.slice(-15);
    const bulletPattern = /^[-*•]\s+(.+)$/;

    let lastBulletGroupEnd = -1;
    let lastBulletGroupStart = -1;
    for (let i = lastLines.length - 1; i >= 0; i--) {
        const trimmed = lastLines[i].trim();
        if (bulletPattern.test(trimmed)) {
            if (lastBulletGroupEnd === -1) {
                lastBulletGroupEnd = i;
            }
            lastBulletGroupStart = i;
        } else if (lastBulletGroupEnd !== -1 && trimmed.length > 0) {
            break;
        }
    }

    if (lastBulletGroupEnd === -1) {
        return [];
    }

    const suggestions: string[] = [];
    for (let i = lastBulletGroupStart; i <= lastBulletGroupEnd; i++) {
        const trimmed = lastLines[i].trim();
        const match = trimmed.match(bulletPattern);
        if (!match) continue;
        const content = match[1].trim();
        if (content.length > 0 && content.length <= MAX_SUGGESTION_LENGTH && !looksLikeCode(content)) {
            suggestions.push(content);
        }
    }

    return suggestions;
}

/**
 * Extract binary choices from questions
 * Patterns: "是/否", "yes/no", "A还是B", "X or Y"
 */
function extractBinaryChoice(text: string): string[] {
    // Get the last few sentences (where the question likely is)
    const lastPart = text.slice(-500);

    // Pattern: Chinese binary (是/否, 是还是否, etc.)
    if (/[是要]\s*[/／或]\s*否/.test(lastPart)) {
        return ['是', '否'];
    }

    // Pattern: Yes/No questions
    if (/\b(yes)\s*[/or]+\s*(no)\b/i.test(lastPart)) {
        return ['Yes', 'No'];
    }

    // Pattern: Continue/Cancel
    if (/继续\s*[/／或还是]\s*(取消|停止|放弃)/.test(lastPart)) {
        return ['继续', '取消'];
    }
    if (/\b(continue)\s*[/or]+\s*(cancel|stop)\b/i.test(lastPart)) {
        return ['Continue', 'Cancel'];
    }

    // Pattern: "A 还是 B" or "A or B" (extract the actual options)
    const orPattern = /["""]?([^"""\n,，]{2,30})["""]?\s*(?:还是|或者|or)\s*["""]?([^"""\n,，]{2,30})["""]?\s*[?？]/i;
    const orMatch = lastPart.match(orPattern);
    if (orMatch) {
        const optionA = orMatch[1].trim();
        const optionB = orMatch[2].trim();
        if (optionA.length <= MAX_SUGGESTION_LENGTH && optionB.length <= MAX_SUGGESTION_LENGTH) {
            return [optionA, optionB];
        }
    }

    return [];
}

/**
 * Check if text looks like code (should not be a suggestion)
 */
function looksLikeCode(text: string): boolean {
    // Contains code-like patterns
    if (/[{}()[\]<>]/.test(text) && !/^[（）【】「」]/.test(text)) {
        return true;
    }
    // Looks like a file path
    if (/^[/\\]|[/\\]{2,}|\.{2,}[/\\]/.test(text)) {
        return true;
    }
    // Looks like a command
    if (/^(npm|yarn|pnpm|git|cd|ls|cat|rm|mkdir|curl|wget)\s/.test(text)) {
        return true;
    }
    // Contains backticks (inline code)
    if (/`/.test(text)) {
        return true;
    }
    return false;
}

/**
 * Check if the context suggests the bullets are choices
 */
function looksLikeChoiceContext(text: string): boolean {
    const lastPart = text.slice(-200).toLowerCase();

    const choiceIndicators = [
        '选择',
        '选项',
        '请选择',
        '请选',
        '选哪个',
        '要哪个',
        'choose',
        'select',
        'option',
        'prefer',
        'pick',
        'would you like',
        'do you want',
        'which',
        'please choose',
        'please pick',
    ];

    return choiceIndicators.some(indicator => lastPart.includes(indicator));
}

// Legacy export for backward compatibility
export const shouldGenerateSuggestions = (msg: UIMessage): boolean => {
    return extractSuggestionsFromResponse(msg).length > 0;
};

// Legacy export - now just calls extractSuggestionsFromResponse
export const generateSuggestions = async (_model: unknown, messages: UIMessage[]): Promise<string[]> => {
    if (messages.length === 0) return [];
    const lastMessage = messages[messages.length - 1];
    if (lastMessage.role === 'assistant') {
        return extractSuggestionsFromResponse(lastMessage);
    }
    return [];
};
