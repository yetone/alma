/**
 * 合成配方表 — a PRESET, FINITE recipe table over structured events Alma
 * already records. No background agent, no continuous analysis: slots are
 * filled only from what a thread's own data shows (reference links, completed
 * tool calls, written files, attachments), evaluation runs once at the end of
 * a turn, and NOTHING calls an LLM until the user explicitly clicks 提取 —
 * extraction just prefills a composer message that references the filled
 * materials and invokes the alchemy skill.
 */
import { databaseService } from '../database-sqlite';
import type { ChatMessage, ChatThread } from '../database-schema';
import { formatMessageUri, formatReferenceUri, sanitizeReferenceLabel } from '../../shared/lib/references/core';
import { clip } from './registry';
import { uiMessageText } from './messageText';

// ---------------------------------------------------------------------------
// Signals: the structured facts a thread exposes, computed in one cheap pass.
// ---------------------------------------------------------------------------

export interface ThreadSignals {
    threadId: string;
    userTurns: number;
    /** Completed built-in tool names (Write, Edit, Bash, …). */
    toolNames: Set<string>;
    /** Completed MCP tool calls (name contains the server separator or is dynamic). */
    mcpToolNames: Set<string>;
    /** Files written/edited by tools. */
    filesWritten: string[];
    /** User-supplied attachments (file parts / path mentions in user messages). */
    attachments: string[];
    /** Reference kinds mentioned anywhere in the thread (from reference_links). */
    refKinds: Set<string>;
    /** Snippet/prompt refs = captured rules/materials. */
    hasRulesRef: boolean;
    /** The user corrected/refined across several turns. */
    corrections: number;
    /** Anchor ids of the user turns, in order (for extraction sources). */
    userAnchors: Array<{ id: string; slotId: string; text: string }>;
}

const CORRECTION_HINTS = /(不对|不是|重新|再改|改成|应该是|换成|按照|注意|修正|错了|not right|instead|actually|redo|change it|should be)/i;

function isCompletedToolPart(part: Record<string, unknown>): boolean {
    const state = typeof part.state === 'string' ? part.state : '';
    return state === 'done' || state === 'output-available';
}

export function computeThreadSignals(threadId: string): ThreadSignals | null {
    const thread = databaseService.getThreadWithMessages(threadId);
    if (!thread) return null;
    const signals: ThreadSignals = {
        threadId,
        userTurns: 0,
        toolNames: new Set(),
        mcpToolNames: new Set(),
        filesWritten: [],
        attachments: [],
        refKinds: new Set(),
        hasRulesRef: false,
        corrections: 0,
        userAnchors: [],
    };
    for (const m of thread.messages as ChatMessage[]) {
        const role = m.message.role;
        if (role === 'user') {
            signals.userTurns += 1;
            const text = uiMessageText(m.message);
            signals.userAnchors.push({ id: m.id, slotId: m.slotId || m.id, text: clip(text, 60) });
            if (signals.userTurns > 1 && CORRECTION_HINTS.test(text)) signals.corrections += 1;
            for (const part of (m.message.parts || []) as Array<Record<string, unknown>>) {
                if (part.type === 'file' && typeof part.filename === 'string') signals.attachments.push(part.filename);
            }
            continue;
        }
        if (role !== 'assistant') continue;
        for (const part of (m.message.parts || []) as Array<Record<string, unknown>>) {
            const type = typeof part.type === 'string' ? (part.type as string) : '';
            if (type === 'dynamic-tool' && isCompletedToolPart(part)) {
                signals.mcpToolNames.add(String(part.toolName ?? 'tool'));
                continue;
            }
            if (!type.startsWith('tool-') || !isCompletedToolPart(part)) continue;
            const name = type.slice('tool-'.length);
            if (name.includes('__')) signals.mcpToolNames.add(name);
            else signals.toolNames.add(name);
            if (name === 'Write' || name === 'Edit') {
                const input = part.input as { file_path?: unknown } | undefined;
                if (input && typeof input.file_path === 'string') signals.filesWritten.push(input.file_path);
            }
        }
    }
    signals.filesWritten = Array.from(new Set(signals.filesWritten));
    for (const link of databaseService.getReferenceLinksForThread(threadId)) {
        signals.refKinds.add(link.to_kind);
        if (link.to_kind === 'prompt' || link.to_kind === 'snippet') signals.hasRulesRef = true;
    }
    return signals;
}

// ---------------------------------------------------------------------------
// The recipe table (preset and finite).
// ---------------------------------------------------------------------------

export interface RecipeSlotState {
    key: string;
    label: string;
    filled: boolean;
}

export interface Recipe {
    id: string;
    title: string;
    description: string;
    slots: Array<{ key: string; label: string; filled: (s: ThreadSignals) => boolean }>;
}

export const RECIPES: Recipe[] = [
    {
        id: 'repeatable-doc-task',
        title: '可重复的文档/报表任务',
        description: '输入材料 + 多轮口径修正 + 成功产出 —— 可以提取成一个下次直接运行的任务。',
        slots: [
            { key: 'input', label: '输入材料（附件或文件引用）', filled: s => s.attachments.length > 0 || s.refKinds.has('file') },
            { key: 'rules', label: '统计/格式口径（修正轮次或规则引用）', filled: s => s.corrections >= 2 || s.hasRulesRef },
            { key: 'toolchain', label: '成功的工具链', filled: s => s.toolNames.size > 0 || s.mcpToolNames.size > 0 },
            { key: 'output', label: '最终产出（写出的文件）', filled: s => s.filesWritten.length > 0 },
        ],
    },
    {
        id: 'mcp-pipeline',
        title: '固定的 MCP 处理流程',
        description: '外部工具（MCP）+ 固定格式产出 —— 可以提取成放入新材料即可复跑的流程。',
        slots: [
            { key: 'material', label: '输入材料', filled: s => s.attachments.length > 0 || s.refKinds.has('file') || s.refKinds.has('snippet') },
            { key: 'mcp', label: '成功的 MCP 工具调用', filled: s => s.mcpToolNames.size > 0 },
            { key: 'output', label: '固定格式产出', filled: s => s.filesWritten.length > 0 },
        ],
    },
    {
        id: 'thread-to-workflow',
        title: '把这次对话提炼成工作流',
        description: '这条线程已经跑通了一件多步骤的事 —— 可以提炼成 Skill/工作流，下次一句话复用。',
        slots: [
            { key: 'depth', label: '足够的来回打磨（≥5 个用户回合）', filled: s => s.userTurns >= 5 },
            { key: 'work', label: '实际产出（文件或多种工具）', filled: s => s.filesWritten.length > 0 || s.toolNames.size + s.mcpToolNames.size >= 3 },
            { key: 'materials', label: '沉淀的材料（引用过的对象）', filled: s => s.refKinds.size > 0 },
        ],
    },
];
type RecipeText = Pick<Recipe, 'title' | 'description'> & { slots: Record<string, string> };

function recipeLanguage(language: string): string {
    const l = language.trim().toLowerCase().replaceAll('_', '-');
    if (l.startsWith('zh')) return 'zh';
    if (l.startsWith('ja')) return 'ja';
    if (l.startsWith('ko')) return 'ko';
    if (l.startsWith('ru')) return 'ru';
    if (l.startsWith('tr')) return 'tr';
    if (l.startsWith('vi')) return 'vi';
    return l ? 'en' : 'zh';
}

const RECIPE_TEXTS: Record<string, Record<string, RecipeText>> = {
    en: {
        'repeatable-doc-task': {
            title: 'Repeatable document/report task',
            description: 'Input materials + several rule corrections + a successful result — extract it into a task that can run directly next time.',
            slots: {
                input: 'Input materials (attachments or file references)',
                rules: 'Calculation/format rules (correction rounds or rule references)',
                toolchain: 'Successful toolchain',
                output: 'Final output (written files)',
            },
        },
        'mcp-pipeline': {
            title: 'Fixed MCP processing flow',
            description: 'External tools (MCP) + fixed-format output — extract it into a flow that can rerun when new materials are provided.',
            slots: { material: 'Input materials', mcp: 'Successful MCP tool calls', output: 'Fixed-format output' },
        },
        'thread-to-workflow': {
            title: 'Extract this conversation into a workflow',
            description: 'This thread has completed a multi-step task — extract it as a Skill/workflow that can be reused with one sentence next time.',
            slots: {
                depth: 'Enough back-and-forth refinement (≥5 user turns)',
                work: 'Actual output (files or multiple tools)',
                materials: 'Collected materials (referenced objects)',
            },
        },
    },
    ja: {
        'repeatable-doc-task': {
            title: '繰り返せる文書／レポート作業',
            description: '入力資料 + 複数回の基準修正 + 成果物 —— 次回から直接実行できるタスクとして抽出できます。',
            slots: {
                input: '入力資料（添付またはファイル参照）',
                rules: '集計／書式の基準（修正回数またはルール参照）',
                toolchain: '成功したツールチェーン',
                output: '最終成果物（書き出したファイル）',
            },
        },
        'mcp-pipeline': {
            title: '固定の MCP 処理フロー',
            description: '外部ツール（MCP）+ 固定形式の成果物 —— 新しい資料を入れるだけで再実行できるフローとして抽出できます。',
            slots: { material: '入力資料', mcp: '成功した MCP ツール呼び出し', output: '固定形式の成果物' },
        },
        'thread-to-workflow': {
            title: 'この会話をワークフローに抽出',
            description: 'このスレッドでは複数ステップの作業が完了しています —— 次回一言で再利用できる Skill／ワークフローとして抽出できます。',
            slots: {
                depth: '十分な往復のブラッシュアップ（ユーザーの発話 5 回以上）',
                work: '実際の成果物（ファイルまたは複数のツール）',
                materials: '蓄積した資料（参照したオブジェクト）',
            },
        },
    },
    ko: {
        'repeatable-doc-task': {
            title: '반복 가능한 문서/보고서 작업',
            description: '입력 자료 + 여러 차례 기준 수정 + 성공적인 결과물 —— 다음에 바로 실행할 수 있는 작업으로 추출할 수 있어요.',
            slots: {
                input: '입력 자료(첨부 파일 또는 파일 참조)',
                rules: '통계/서식 기준(수정 회차 또는 규칙 참조)',
                toolchain: '성공한 툴체인',
                output: '최종 결과물(작성된 파일)',
            },
        },
        'mcp-pipeline': {
            title: '고정된 MCP 처리 흐름',
            description: '외부 툴(MCP) + 고정 형식 결과물 —— 새 자료를 넣기만 하면 다시 실행할 수 있는 흐름으로 추출할 수 있어요.',
            slots: { material: '입력 자료', mcp: '성공한 MCP 툴 호출', output: '고정 형식 결과물' },
        },
        'thread-to-workflow': {
            title: '이 대화를 워크플로로 추출',
            description: '이 스레드에서 여러 단계의 작업이 완료됐어요 —— 다음에 한마디로 다시 쓸 skill/워크플로로 추출할 수 있어요.',
            slots: { depth: '충분한 반복 개선(사용자 turn 5회 이상)', work: '실제 결과물(파일 또는 여러 툴)', materials: '정리된 자료(참조한 객체)' },
        },
    },
    ru: {
        'repeatable-doc-task': {
            title: 'Повторяемая работа с документами/отчётами',
            description: 'Входные материалы + несколько уточнений правил + успешный результат — можно извлечь в задачу для запуска в следующий раз.',
            slots: {
                input: 'Входные материалы (вложения или ссылки на файлы)',
                rules: 'Правила подсчёта/формата (уточнения или ссылки на правила)',
                toolchain: 'Успешная цепочка инструментов',
                output: 'Итоговый результат (созданные файлы)',
            },
        },
        'mcp-pipeline': {
            title: 'Фиксированный процесс MCP',
            description:
                'Внешние инструменты (MCP) + результат в фиксированном формате — можно извлечь в процесс, который повторно запускается с новыми материалами.',
            slots: { material: 'Входные материалы', mcp: 'Успешный вызов инструмента MCP', output: 'Результат в фиксированном формате' },
        },
        'thread-to-workflow': {
            title: 'Извлечь этот разговор в рабочий процесс',
            description: 'В этой ветке успешно выполнена многоэтапная задача — её можно извлечь как Skill/рабочий процесс и использовать снова одной фразой.',
            slots: {
                depth: 'Достаточно итераций улучшения (≥5 ходов пользователя)',
                work: 'Практический результат (файлы или несколько инструментов)',
                materials: 'Собранные материалы (использованные объекты)',
            },
        },
    },
    tr: {
        'repeatable-doc-task': {
            title: 'Tekrarlanabilir belge/rapor görevi',
            description:
                'Girdi malzemeleri + birden çok kural düzeltmesi + başarılı çıktı — bir sonraki çalıştırmada doğrudan kullanılacak göreve dönüştürülebilir.',
            slots: {
                input: 'Girdi malzemeleri (ekler veya dosya referansları)',
                rules: 'Hesaplama/biçim kuralları (düzeltmeler veya kural referansları)',
                toolchain: 'Başarılı araç zinciri',
                output: 'Son çıktı (oluşturulan dosya)',
            },
        },
        'mcp-pipeline': {
            title: 'Sabit MCP işleme akışı',
            description: 'Harici araçlar (MCP) + sabit biçimli çıktı — yeni malzemeler verilince yeniden çalıştırılacak bir akışa dönüştürülebilir.',
            slots: { material: 'Girdi malzemeleri', mcp: 'Başarılı MCP araç çağrısı', output: 'Sabit biçimli çıktı' },
        },
        'thread-to-workflow': {
            title: 'Bu konuşmayı iş akışına çıkar',
            description: 'Bu iş parçacığında çok adımlı bir iş tamamlandı — bir sonraki sefer tek cümleyle kullanılacak Skill/iş akışına dönüştürülebilir.',
            slots: {
                depth: 'Yeterli yinelemeli iyileştirme (≥5 kullanıcı turu)',
                work: 'Gerçek çıktı (dosya veya birden çok araç)',
                materials: 'Biriktirilmiş malzemeler (başvurulan nesneler)',
            },
        },
    },
    vi: {
        'repeatable-doc-task': {
            title: 'Tác vụ tài liệu/báo cáo có thể lặp lại',
            description: 'Tài liệu đầu vào + nhiều vòng sửa quy tắc + đầu ra thành công —— có thể trích xuất thành tác vụ chạy trực tiếp lần sau.',
            slots: {
                input: 'Tài liệu đầu vào (tệp đính kèm hoặc tham chiếu tệp)',
                rules: 'Quy tắc thống kê/định dạng (vòng sửa hoặc tham chiếu quy tắc)',
                toolchain: 'Chuỗi công cụ thành công',
                output: 'Đầu ra cuối (tệp đã ghi)',
            },
        },
        'mcp-pipeline': {
            title: 'Quy trình xử lý MCP cố định',
            description: 'Công cụ bên ngoài (MCP) + đầu ra định dạng cố định —— có thể trích xuất thành quy trình chạy lại khi đưa tài liệu mới vào.',
            slots: { material: 'Tài liệu đầu vào', mcp: 'Lời gọi công cụ MCP thành công', output: 'Đầu ra định dạng cố định' },
        },
        'thread-to-workflow': {
            title: 'Trích xuất cuộc trò chuyện này thành quy trình',
            description: 'Luồng này đã hoàn thành một việc nhiều bước —— có thể trích xuất thành Skill/quy trình để dùng lại bằng một câu lần sau.',
            slots: {
                depth: 'Đủ số vòng hoàn thiện (≥5 lượt người dùng)',
                work: 'Đầu ra thực tế (tệp hoặc nhiều công cụ)',
                materials: 'Tài liệu đã tích lũy (đối tượng đã tham chiếu)',
            },
        },
    },
    zh: {
        'repeatable-doc-task': {
            title: '可重复的文档/报表任务',
            description: '输入材料 + 多轮口径修正 + 成功产出 —— 可以提取成一个下次直接运行的任务。',
            slots: {
                input: '输入材料（附件或文件引用）',
                rules: '统计/格式口径（修正轮次或规则引用）',
                toolchain: '成功的工具链',
                output: '最终产出（写出的文件）',
            },
        },
        'mcp-pipeline': {
            title: '固定的 MCP 处理流程',
            description: '外部工具（MCP）+ 固定格式产出 —— 可以提取成放入新材料即可复跑的流程。',
            slots: { material: '输入材料', mcp: '成功的 MCP 工具调用', output: '固定格式产出' },
        },
        'thread-to-workflow': {
            title: '把这次对话提炼成工作流',
            description: '这条线程已经跑通了一件多步骤的事 —— 可以提炼成 Skill/工作流，下次一句话复用。',
            slots: { depth: '足够的来回打磨（≥5 个用户回合）', work: '实际产出（文件或多种工具）', materials: '沉淀的材料（引用过的对象）' },
        },
    },
};

function localizedRecipes(language: string): Recipe[] {
    const texts = RECIPE_TEXTS[recipeLanguage(language)] ?? RECIPE_TEXTS.en;
    return RECIPES.map(recipe => {
        const text = texts[recipe.id];
        return text
            ? {
                  ...recipe,
                  title: text.title,
                  description: text.description,
                  slots: recipe.slots.map(slot => ({ ...slot, label: text.slots[slot.key] ?? slot.label })),
              }
            : recipe;
    });
}

type PromptText = { intro: string; materials: string; session: string; anchor: string; output: string; mcp: string; tools: string; requirements: string };

function promptForLanguage(language: string): PromptText {
    switch (recipeLanguage(language)) {
        case 'en':
            return {
                intro: 'Extract the already-working “%s” in this thread into a reusable, traceable object (using the alchemy skill).',
                materials: 'Materials:',
                session: '- This conversation @',
                anchor: '- Key turn @',
                output: '- Output files: ',
                mcp: '- MCP tools used: ',
                tools: '- Tools used: ',
                requirements:
                    "Requirements: first read the referenced turns above to restore the conventions and workflow; choose the most suitable form (Skill / scheduled task / Agent / plan template) and create it directly; give it a task-appropriate name; after creating it, provide the object's alma:// reference and explain how to use it with one sentence next time.",
            };
        case 'ja':
            return {
                intro: 'このスレッドで完了した「%s」を、再利用可能で追跡可能なオブジェクトとして抽出してください（alchemy スキルを使用）。',
                materials: '資料：',
                session: '- この会話 @',
                anchor: '- 重要な往復 @',
                output: '- 出力ファイル: ',
                mcp: '- 使用した MCP ツール: ',
                tools: '- 使用したツール: ',
                requirements:
                    '要件：上の参照された往復を先に読み、基準と手順を復元してください。最適な形（Skill / 定期タスク / Agent / 計画テンプレート）を選んで直接作成し、タスクに合う名前を付けてください。作成後、オブジェクトの alma:// 参照と次回に一言で使う方法を示してください。',
            };
        case 'ko':
            return {
                intro: '이 스레드에서 완료한 "%s"을(를) 재사용 가능하고 추적할 수 있는 객체로 추출해 주세요(alchemy skill 사용).',
                materials: '자료:',
                session: '- 이 대화 @',
                anchor: '- 핵심 turn @',
                output: '- 결과 파일: ',
                mcp: '- 사용한 MCP 툴: ',
                tools: '- 사용한 툴: ',
                requirements:
                    '요구 사항: 위에서 인용한 turn을 먼저 읽고 기준과 흐름을 복원하세요. 가장 알맞은 형태(Skill / 예약 작업 / 에이전트 / 계획 템플릿)를 골라 직접 만들고, 작업에 맞는 이름을 지으세요. 만든 뒤 객체의 alma:// 참조와 다음에 한 문장으로 사용하는 방법을 알려 주세요.',
            };
        case 'ru':
            return {
                intro: 'Извлеките уже выполненный в этой ветке процесс «%s» в пригодный для повторного использования и отслеживаемый объект (с помощью навыка alchemy).',
                materials: 'Материалы:',
                session: '- Этот разговор @',
                anchor: '- Ключевой ход @',
                output: '- Файлы результата: ',
                mcp: '- Использованные инструменты MCP: ',
                tools: '- Использованные инструменты: ',
                requirements:
                    'Требования: сначала прочитайте указанные выше ходы, чтобы восстановить правила и процесс; выберите подходящую форму (Skill / запланированная задача / Agent / шаблон плана) и создайте её; дайте имя по задаче; после создания укажите ссылку alma:// на объект и объясните, как использовать его в следующий раз одной фразой.',
            };
        case 'tr':
            return {
                intro: 'Bu iş parçacığında tamamlanan “%s” sürecini yeniden kullanılabilir ve izlenebilir bir nesne olarak çıkarın (alchemy becerisini kullanın).',
                materials: 'Malzemeler:',
                session: '- Bu konuşma @',
                anchor: '- Önemli tur @',
                output: '- Çıktı dosyaları: ',
                mcp: '- Kullanılan MCP araçları: ',
                tools: '- Kullanılan araçlar: ',
                requirements:
                    'Gereksinimler: önce yukarıdaki referans verilen turları okuyup kuralları ve akışı yeniden oluşturun; en uygun biçimi (Skill / zamanlanmış görev / Agent / plan şablonu) seçip doğrudan oluşturun; göreve uygun bir ad verin; oluşturduktan sonra nesnenin alma:// referansını verin ve bir sonraki sefer tek cümleyle nasıl kullanılacağını açıklayın.',
            };
        case 'vi':
            return {
                intro: 'Hãy trích xuất “%s” đã hoàn tất trong luồng này thành một đối tượng có thể tái sử dụng và truy vết (dùng kỹ năng alchemy).',
                materials: 'Tài liệu:',
                session: '- Cuộc trò chuyện này @',
                anchor: '- Lượt trao đổi chính @',
                output: '- Tệp đầu ra: ',
                mcp: '- Công cụ MCP đã dùng: ',
                tools: '- Công cụ đã dùng: ',
                requirements:
                    'Yêu cầu: trước hết đọc các lượt được tham chiếu ở trên để khôi phục quy tắc và quy trình; chọn dạng phù hợp nhất (Skill / tác vụ định kỳ / Agent / mẫu kế hoạch) và tạo trực tiếp; đặt tên phù hợp với tác vụ; sau khi tạo, đưa tham chiếu alma:// của đối tượng và giải thích cách dùng bằng một câu vào lần sau.',
            };
        default:
            return {
                intro: '请把这条线程里已经跑通的「%s」提取成一个可复用、可追溯的对象（用 alchemy 炼丹炉技能）。',
                materials: '材料：',
                session: '- 本次会话 @',
                anchor: '- 关键回合 @',
                output: '- 产出文件: ',
                mcp: '- 用到的 MCP 工具: ',
                tools: '- 用到的工具: ',
                requirements:
                    '要求：先读取上面引用的回合还原口径与流程；选择最合适的形态（Skill / 定时任务 / Agent / 计划模板）并直接创建；名字用中文、贴合任务；创建完成后给出对象的 alma:// 引用,并说明下次如何一句话使用。',
            };
    }
}

function userMessageLabel(language: string): string {
    switch (recipeLanguage(language)) {
        case 'en':
            return 'User message';
        case 'ja':
            return 'ユーザーメッセージ';
        case 'ko':
            return '사용자 메시지';
        case 'ru':
            return 'Сообщение пользователя';
        case 'tr':
            return 'Kullanıcı mesajı';
        case 'vi':
            return 'Tin nhắn người dùng';
        default:
            return '用户消息';
    }
}

export interface ReadyRecipe {
    id: string;
    title: string;
    description: string;
    slots: RecipeSlotState[];
    extractPrompt: string;
}

export type RecipeStateMap = Record<string, 'notified' | 'dismissed' | 'extracted'>;

function buildExtractPrompt(recipe: Recipe, signals: ThreadSignals, thread: ChatThread, language: string): string {
    const pt = promptForLanguage(language);
    const materials: string[] = [];
    materials.push(`${pt.session}[${sanitizeReferenceLabel(thread.title)}](${formatReferenceUri('thread', signals.threadId)})`);
    for (const a of signals.userAnchors.slice(0, 4)) {
        materials.push(
            `${pt.anchor}[${sanitizeReferenceLabel(clip(a.text, 30) || userMessageLabel(language))}](${formatMessageUri(signals.threadId, a.slotId)})`
        );
    }
    if (signals.filesWritten.length) materials.push(`${pt.output}${signals.filesWritten.slice(0, 5).join(', ')}`);
    if (signals.mcpToolNames.size) materials.push(`${pt.mcp}${Array.from(signals.mcpToolNames).slice(0, 6).join(', ')}`);
    if (signals.toolNames.size) materials.push(`${pt.tools}${Array.from(signals.toolNames).slice(0, 8).join(', ')}`);
    return [pt.intro.replace('%s', recipe.title), '', pt.materials, ...materials, '', pt.requirements].join('\n');
}

/**
 * Evaluate all recipes for a thread.
 * - `fresh`: fully filled AND never surfaced — the ones a turn-end broadcast announces.
 * - `open`: fully filled and not dismissed/extracted (includes already-notified) —
 *   what the banner shows when a thread is (re)opened.
 */
export function evaluateRecipes(
    threadId: string,
    language = ''
): {
    fresh: ReadyRecipe[];
    open: ReadyRecipe[];
    all: Array<{ id: string; title: string; slots: RecipeSlotState[] }>;
} {
    const signals = computeThreadSignals(threadId);
    const thread = databaseService.getThreadById(threadId);
    if (!signals || !thread) return { fresh: [], open: [], all: [] };
    const state = ((thread.metadata as Record<string, unknown> | null)?.recipeState ?? {}) as RecipeStateMap;
    const fresh: ReadyRecipe[] = [];
    const open: ReadyRecipe[] = [];
    const all: Array<{ id: string; title: string; slots: RecipeSlotState[] }> = [];
    for (const recipe of localizedRecipes(language)) {
        const slots = recipe.slots.map(s => ({ key: s.key, label: s.label, filled: s.filled(signals) }));
        all.push({ id: recipe.id, title: recipe.title, slots });
        if (!slots.every(s => s.filled)) continue;
        const ready: ReadyRecipe = {
            id: recipe.id,
            title: recipe.title,
            description: recipe.description,
            slots,
            extractPrompt: buildExtractPrompt(recipe, signals, thread, language),
        };
        if (state[recipe.id] === 'dismissed' || state[recipe.id] === 'extracted') continue;
        open.push(ready);
        if (!state[recipe.id]) fresh.push(ready);
    }
    return { fresh, open, all };
}

export function markRecipeState(threadId: string, recipeId: string, value: 'notified' | 'dismissed' | 'extracted'): void {
    const thread = databaseService.getThreadById(threadId);
    if (!thread) return;
    const metadata = { ...((thread.metadata as Record<string, unknown> | null) ?? {}) };
    const state = { ...((metadata.recipeState as RecipeStateMap | undefined) ?? {}) };
    state[recipeId] = value;
    metadata.recipeState = state;
    databaseService.updateThread(threadId, { metadata } as never, { skipUpdatedAt: true });
}

// ---------------------------------------------------------------------------
// Turn-end trigger (event-driven; nothing runs between turns).
// ---------------------------------------------------------------------------

const pendingEval = new Set<string>();

/**
 * Called from the thread_generating(false) broadcast choke point. Debounced
 * per thread via a microtask set; failures are swallowed (recipes are a hint,
 * never a hazard). Broadcasts at most one `recipe_ready` per (thread, recipe)
 * lifetime — the notified state persists in thread metadata.
 */
export function scheduleRecipeEvaluation(threadId: string, broadcast: (type: string, data: unknown) => void): void {
    if (pendingEval.has(threadId)) return;
    pendingEval.add(threadId);
    setTimeout(() => {
        pendingEval.delete(threadId);
        runRecipeEvaluation(threadId, broadcast);
    }, 250);
}

/**
 * The evaluation scheduleRecipeEvaluation's timer runs. go-bridge(recipes):
 * the Go server runs it (server-go/internal/refs/recipes.go) and hands it
 * back here (threads-rt `recipes-eval`) for a thread it cannot read exactly.
 */
export function runRecipeEvaluation(threadId: string, broadcast: (type: string, data: unknown) => void): void {
    try {
        const { fresh } = evaluateRecipes(threadId);
        for (const recipe of fresh) {
            markRecipeState(threadId, recipe.id, 'notified');
            broadcast('recipe_ready', { threadId, recipe });
        }
    } catch (err) {
        console.warn('[Recipes] evaluation failed:', err instanceof Error ? err.message : err);
    }
}

/**
 * go-bridge(recipes): with the Go server's URL (ALMA_GO_RECIPES_URL), the
 * turn end goes there, which debounces and evaluates as
 * scheduleRecipeEvaluation does; `local` (the Node scheduler) otherwise.
 */
export function recipeTurnEnd(goUrl: string, post: (base: string, path: string, body: unknown) => Promise<unknown>, threadId: string, local: () => void): void {
    if (!goUrl) return local();
    void post(goUrl, '/__alma_go/recipes-node', { op: 'turn-end', threadId }).catch(err => {
        console.warn('[Recipes] schedule failed:', err instanceof Error ? err.message : err);
    });
}
