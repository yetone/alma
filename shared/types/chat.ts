import { FileUIPart, TextUIPart, UIMessage, ToolUIPart, DynamicToolUIPart } from 'ai';
import { ChatMessageMetadata, ReasoningEffort } from 'electron/database-schema';
import type { ChatMessageReplyTo } from 'electron/database-schema';
export type { ChatMessageReplyTo };
import type {
    AgentCrewTimeline,
    AgentHandoffPacket,
    AgentHandoffRecord,
    AgentMissionRecord,
    AgentMissionWithTimeline,
    AgentRunRecord,
    MissionSprintRecord,
    SprintContractRecord,
    SprintEvaluationRecord,
    SprintCriterion,
    SprintGrade,
    HarnessPhase,
    HarnessRole,
    HarnessProgressEvent,
} from '../lib/agentCrew';

export interface GenerationCompletedData {
    threadId: string;
    assistantMessageId?: string;
    source?: string;
    /** Nothing to tell the user (heartbeat all-clear): don't mark the thread unread. */
    quiet?: boolean;
    cronRunId?: string;
    cronAttemptId?: string;
    model: string;
    providerId: string;
    usage?: {
        inputTokens?: number;
        outputTokens?: number;
        totalTokens?: number;
        reasoningTokens?: number;
        cachedInputTokens?: number; // Cache read tokens
        cacheWriteInputTokens?: number; // Cache write tokens
    };
    toolCallsCount: number;
    durationMs: number;
    fromQuickChat?: boolean;
    turnEndReason?: string; // Why the LLM turn ended (e.g. "stop", "length", "error", "abort", etc.)
}

export type ToolAnalysisStage = 'analyzing' | 'selecting' | 'ready';

export interface ToolAnalysisProgress {
    stage: ToolAnalysisStage;
    message: string;
    selectedTools?: string[];
}

export type SkillAnalysisStage = 'analyzing' | 'selecting' | 'ready';

export interface SkillAnalysisProgress {
    stage: SkillAnalysisStage;
    message: string;
    selectedSkills?: string[];
}

export interface SkillAnalysisProgressData {
    threadId: string;
    stage: SkillAnalysisStage;
    message: string;
    selectedSkills?: string[];
}

// Skill extraction (auto-extract skills from long conversations)
export type SkillExtractionStage = 'analyzing' | 'extracting' | 'saving' | 'done' | 'skipped';

export interface ExtractedSkillInfo {
    id: string;
    name: string;
    description: string;
    path: string;
    action: 'created' | 'updated';
}

export interface SkillExtractionProgressData {
    threadId: string;
    messageId: string;
    stage: SkillExtractionStage;
    message: string;
    extractedSkill?: ExtractedSkillInfo;
}

export type MemoryRetrievalStage = 'retrieving' | 'ready';

export interface RetrievedMemory {
    id: string;
    content: string;
}

export interface MemoryRetrievalProgress {
    stage: MemoryRetrievalStage;
    message: string;
    retrievedMemories?: RetrievedMemory[];
}

export interface MemoryRetrievalProgressData {
    threadId: string;
    stage: MemoryRetrievalStage;
    message: string;
    retrievedMemories?: RetrievedMemory[];
}

export interface BroadcastMessage {
    type:
        | 'cron_state_changed'
        | 'personal_state_changed'
        | 'sync_connected'
        | 'thread_created'
        | 'thread_updated'
        | 'thread_deleted'
        | 'thread_workspace_set'
        | 'thread_generating'
        | 'generating_snapshot'
        | 'thread_focus'
        | 'title_generating'
        | 'title_generated'
        | 'message_added'
        | 'message_updated'
        | 'message_streaming'
        | 'message_delta'
        | 'message_sync'
        | 'message_deleted'
        | 'message_rollback'
        | 'generation_error'
        | 'error'
        | 'generation_completed'
        | 'image_generating'
        | 'tool_analysis_progress'
        | 'skill_analysis_progress'
        | 'memory_retrieval_progress'
        | 'skill_extraction_progress'
        | 'context_compaction_started'
        | 'context_compacted'
        | 'context_usage_update'
        | 'context_overflow_detected'
        | 'terminal_created'
        | 'terminal_closed'
        | 'todo_update'
        | 'plan_update'
        | 'subagent_message_added'
        | 'subagent_message_delta'
        | 'subagent_message_completed'
        | 'ptc_inner_call'
        | 'workspace_created'
        | 'workspace_updated'
        | 'workspace_deleted'
        | 'remote_host_created'
        | 'remote_host_deleted'
        | 'remote_host_status'
        | 'tool_group_summary'
        | 'reference_open'
        | 'reference_snippet_created'
        | 'reference_snippet_updated'
        | 'reference_link_changed'
        | 'scratch_refs_changed'
        | 'scratch_ref_expiring'
        | 'recipe_ready'
        | 'crystal_contour_changed'
        | 'crystal_nucleus_formed'
        | 'crystal_seed_created'
        | 'crystal_material_added'
        | 'crystal_woken'
        | 'crystal_ready'
        | 'crystal_formalized'
        | 'crystal_dismissed'
        | 'crystal_restored'
        | 'thread_brief_updated'
        | 'thread_brief_config_changed'
        | 'project_suggestion'
        | 'project_suggestion_updated'
        // Team hosting started/stopped (electron/team/core.ts) — mirrored on /ws/team
        | 'team_status';

    data:
        | ChatThread
        | ChatMessage
        | { id: string; threadId?: string }
        | {
              threadId: string;
              model?: string;
              providerId?: string;
              error: string;
              details?: {
                  message: string;
                  statusCode?: number;
                  type?: string;
                  code?: string;
                  retryable?: boolean;
                  responseBody?: string;
              };
          }
        | GenerationCompletedData
        | ToolAnalysisProgressData
        | MemoryRetrievalProgressData
        // eslint-disable-next-line @typescript-eslint/no-explicit-any
        | any;
    timestamp: string;
}

export interface ToolAnalysisProgressData {
    threadId: string;
    stage: ToolAnalysisStage;
    message: string;
    selectedTools?: string[];
}

export interface ContextUsageData {
    threadId: string;
    usagePercent: number;
    totalTokens: number;
    contextWindow: number;
}

export interface ChatMessage {
    id: string;
    threadId: string;
    message: UIMessage;
    timestamp: string;
    metadata: ChatMessageMetadata;
    createdAt: string;
    updatedAt: string;
    parentToolCallId?: string | null; // For subagent messages, links to parent tool-Task part
    /** Logical slot shared by every version of this message (edit/retry). Defaults to the message id. */
    slotId?: string | null;
}

// File change from Write or Edit tool call
export type ThreadFileChangeType = 'write' | 'edit';

export interface ThreadFileWriteChange {
    type: 'write';
    filePath: string;
    content: string;
    /** Content of the previous Write to the same path, when one exists — a re-Write renders as a diff against it. */
    previousContent?: string;
    bytesWritten: number;
    toolCallId: string;
    messageId: string;
    timestamp: string;
}

export interface ThreadFileEditChange {
    type: 'edit';
    filePath: string;
    oldString: string;
    newString: string;
    replaceAll: boolean;
    toolCallId: string;
    messageId: string;
    timestamp: string;
}

export type ThreadFileChange = ThreadFileWriteChange | ThreadFileEditChange;

// Legacy type for backwards compatibility
export type ThreadFileWrite = ThreadFileWriteChange;

// GTD status types for advanced sidebar mode
export type GTDStatus = 'inbox' | 'todo' | 'in_progress' | 'done' | 'archived';

// Thread metadata stored in JSON column
export interface ChatThreadMetadata {
    chronology?:
        | import('../lib/conversationTime').ConversationChronology
        | {
              firstUserMessageAt: string | null;
              lastUserMessageAt: string | null;
              coverage: 'observed-since-update';
          };
    showHiddenFiles?: boolean;
    // GTD fields for advanced sidebar mode
    gtdStatus?: GTDStatus;
    labelIds?: string[]; // Array of label IDs assigned to this thread
    // Cron job threads (hidden from sidebar)
    isCron?: boolean;
    // A team channel's thread (electron/team/core.ts) — lives on the Team page, not in the thread list
    teamChannel?: boolean;
    // A bot room member's hidden thread (server-go bots) — the room's machinery, in no list or search
    botLane?: { botId: string; roomThreadId: string };
    // One of the organizer's own threads, shared with the team — stays in the sidebar
    teamShared?: boolean;
    // Per-thread worktree choice made at new-chat time. Overrides the
    // workspace's autoWorktree setting; undefined means follow it.
    useWorktree?: boolean;
    /**
     * Set once, by the background brief pipeline, when it moved this thread
     * from inbox to 待办 because the user voiced a later commitment. The quote
     * is provenance: the user can always see WHY a thread got tagged, and the
     * record's presence is what stops the automation ever tagging it again.
     */
    autoTodo?: { at: string; what: string; quote: string };
    /**
     * The thread this one was forked from (Create Branch, /fork, a side
     * chat). parentThreadId alone also links a channel's `/new`
     * continuation; this is what tells a fork apart, so the sidebar can
     * nest it under its source.
     */
    branchOf?: string;
    /** The bot this chat is with: one branched from that bot's DM. */
    botChat?: { botId: string };
    /**
     * The Alma lead thread that spawned or attached this child thread.
     * Persisted on the thread itself so sidebar nesting and parent→child
     * status sync survive lead panel archive, stopLead, restart, and mobile sync.
     */
    leadParentId?: string;
    /**
     * Recorded when a parent lead thread cascaded `done` or `archived` to this
     * child thread, so Undo / Unarchive on the parent restores the child's
     * previous status without clobbering unrelated or manually-changed threads.
     */
    leadStatusCascade?: { by: string; to: 'done' | 'archived'; from: string } | null;
}

export interface ChatThread {
    id: string;
    title: string;
    model?: string;
    tools?: string[] | '__auto__'; // Tool selection: array of tool keys or '__auto__'
    toolsCompactView?: boolean; // Tool selector compact view preference
    promptAppId?: string | null;
    workspaceId?: string | null;
    artifactWorkspaceId?: string | null;
    isGenerating: boolean;
    isFavorited?: boolean;
    /** Whether this favorited thread is pinned to the top of Favorites */
    isFavoritePinned?: boolean;
    /** Optional manual ordering among pinned favorites (larger = higher priority) */
    favoritePinnedOrder?: number | null;
    /** Stable cross-project shortcut slot in the project sidebar (1-3). */
    sidebarPinSlot?: number | null;
    isIncognito?: boolean;
    enableArtifacts?: boolean;
    reasoningEffort?: ReasoningEffort;
    /** Fast mode: priority service tier on models that offer it */
    fastMode?: boolean;
    skillIds?: string[] | '__auto_skill__';
    metadata?: ChatThreadMetadata;
    createdAt: string;
    updatedAt: string;
}

export interface ChatThreadWithMessages extends ChatThread {
    messages: ChatMessage[];
}

export interface ThreadSearchResult extends ChatThread {
    matchCount: number;
    messages: ChatMessage[];
}

export type {
    AgentCrewTimeline,
    AgentHandoffPacket,
    AgentHandoffRecord,
    AgentMissionRecord,
    AgentMissionWithTimeline,
    AgentRunRecord,
    MissionSprintRecord,
    SprintContractRecord,
    SprintEvaluationRecord,
    SprintCriterion,
    SprintGrade,
    HarnessPhase,
    HarnessRole,
    HarnessProgressEvent,
};

// WebSearch result types
export interface WebSearchResultItem {
    citationIndex?: number;
    title: string;
    url: string;
    snippet?: string;
    markdown?: string;
    summary?: string;
    fetchedAt?: string;
    truncated?: boolean;
    wordCount?: number;
    error?: string;
}

export interface WebSearchResult {
    query: string;
    results: WebSearchResultItem[];
}

// Queued message for messages submitted while generation is in progress
export interface QueuedMessage {
    id: string;
    content: string;
    attachedFiles: Array<{
        file: File;
        dataUrl?: string;
        mediaType?: string;
        filePath?: string;
    }>;
    timestamp: string;
    /** Message this one replies to (metadata.replyTo), carried until it is sent. */
    replyTo?: ChatMessageReplyTo;
}

// Re-export UI types from ai package for convenience
export type { FileUIPart, TextUIPart, UIMessage, ToolUIPart, DynamicToolUIPart };
