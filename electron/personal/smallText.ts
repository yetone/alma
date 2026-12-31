import { generateText } from 'ai';
import { getAIModelByProviderId } from '../ai-model';
import { normalizeAuxThinking, type AuxThinking } from '../aux-reasoning';
import { databaseService } from '../database-sqlite';
import { parseModelString } from '../model-utils';
import { toolModelTimeoutMs } from '../network';
import { getEffectiveToolModel } from '../tool-model';

// Read the pair together. Clearing the model also stops any saved thinking
// choice from affecting the inherited tool model.
function quickReplyChoice(): { model?: string; thinking?: AuxThinking } {
    const row = databaseService.getSettings();
    if (row) {
        try {
            const settings = JSON.parse(row.settingsData);
            const quick = settings?.quickReplyModel;
            if (typeof quick?.model === 'string' && quick.model.trim()) {
                return { model: quick.model.trim(), thinking: normalizeAuxThinking(quick.thinking) };
            }
            if (settings?.toolModel?.thinking) return { thinking: normalizeAuxThinking(settings.toolModel.thinking) };
        } catch {
            // Use the same automatic selection as other small completions.
        }
    }
    return {};
}

export async function personalSmallText(system: string, prompt: string, model?: string, quickReply = false): Promise<string | null> {
    try {
        const choice = quickReply && !model ? quickReplyChoice() : {};
        const chosen = model || choice.model || (await getEffectiveToolModel()).model;
        const parsed = chosen && parseModelString(chosen);
        if (!parsed) return null;
        const aiModel = await getAIModelByProviderId(parsed.providerId, parsed.modelId, { auxThinking: choice.thinking });
        if (!aiModel) return null;
        const result = await generateText({ model: aiModel, system, prompt, abortSignal: AbortSignal.timeout(toolModelTimeoutMs(30000)) });
        return result.text?.trim() || null;
    } catch (err) {
        console.warn('[Personal] small model failed:', err instanceof Error ? err.message : err);
        return null;
    }
}
