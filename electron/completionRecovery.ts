export interface CompletionStop {
    aborted: boolean;
    finishReason?: string;
    calledOtherTools: boolean;
    calledCompletion: boolean;
    hasFinalAnswer: boolean;
}

// A prepareStep reminder is not a stopped-stream recovery attempt. Sharing a
// budget lets three ordinary tool steps exhaust recovery before it can run.
export class CompletionRecovery {
    private reminders = 0;
    private retries = 0;
    constructor(private readonly limit = 3) {}

    takeStepReminder(): boolean {
        if (this.reminders >= this.limit) return false;
        this.reminders++;
        return true;
    }

    shouldRetry(stop: CompletionStop): boolean {
        return (
            !stop.aborted &&
            stop.finishReason !== 'error' &&
            stop.finishReason !== 'content-filter' &&
            stop.calledOtherTools &&
            !stop.calledCompletion &&
            !stop.hasFinalAnswer &&
            this.retries < this.limit
        );
    }

    startRetry(): number {
        return ++this.retries;
    }

    get retryCount(): number {
        return this.retries;
    }
}

/**
 * Whether a turn gets the auto-injected AttemptCompletion tool and the
 * "Gemini stopped mid-task" recovery: Gemini text models only, and never
 * through an ACP agent (Antigravity CLI running Gemini). An ACP agent runs its
 * own tools in its own session and never sees AttemptCompletion, so the
 * recovery fired after every agent turn that used a tool and replayed the
 * agent's result-less tool calls into the prompt, which the AI SDK refuses
 * ("Tool results are missing for tool calls …").
 */
export function usesAttemptCompletion(modelId: string, providerType: string | undefined, imageOutput: boolean): boolean {
    return modelId.toLowerCase().includes('gemini') && !imageOutput && providerType !== 'acp' && providerType !== 'gemini-web';
}
