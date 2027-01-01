package refs

// go-bridge(recipes): 合成配方表, electron/references/recipes.ts. The
// turn-end evaluation (Node's thread_generating:false gate posts
// {op:'turn-end', threadId} to RecipesNodePath), GET /api/refs/recipes and
// POST /api/refs/recipes/state are Go's. The gate itself stays in Node's
// broadcastThreadSync, the one ordered choke point every broadcast (a Go
// turn's included) goes through.
//
// Wherever Go cannot reproduce Node's read or write exactly (a read that
// would repair, a value Node would String() or throw on, a cut through a
// surrogate pair), the turn-end evaluation runs in Node (threads-rt
// "recipes-eval") and the routes defer. ALMA_NODE_RECIPES=1 keeps all of it
// in Node.

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/alma/server-go/internal/httpx"
	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/threadshttp"
)

const (
	// RecipesNodePath is where Node's turn-end gate hands a thread over.
	RecipesNodePath = "/__alma_go/recipes-node"
	// RecipesEnv tells the Node child Go evaluates recipes.
	RecipesEnv = "ALMA_GO_RECIPES_URL"
	// recipeDelay is scheduleRecipeEvaluation's setTimeout.
	recipeDelay = 250 * time.Millisecond
	// maxReferenceLabel is core.ts MAX_REFERENCE_LABEL_LENGTH.
	maxReferenceLabel = 80
)

// RecipesEnabled is false under ALMA_NODE_RECIPES=1.
func RecipesEnabled() bool { return os.Getenv("ALMA_NODE_RECIPES") != "1" }

// recipeSignals is ThreadSignals. The sets keep insertion order, as a JS
// Set does.
type recipeSignals struct {
	threadID     string
	userTurns    int
	toolNames    []string
	mcpToolNames []string
	filesWritten []string
	attachments  []string
	refKinds     map[string]bool // a NULL to_kind is refKindNull
	hasRulesRef  bool
	corrections  int
	userAnchors  []recipeAnchor
}

type recipeAnchor struct{ id, slotID, text string }

const refKindNull = "\x00null"

func addOrdered(set []string, v string) []string {
	for _, x := range set {
		if x == v {
			return set
		}
	}
	return append(set, v)
}

// correctionHints is CORRECTION_HINTS. The regexp has no u flag, so /i
// folds ASCII letters only (a non-ASCII letter never canonicalizes to an
// ASCII one), and the CJK alternatives have no case.
var correctionHints = []string{"不对", "不是", "重新", "再改", "改成", "应该是", "换成", "按照", "注意", "修正", "错了",
	"not right", "instead", "actually", "redo", "change it", "should be"}

func hasCorrectionHint(text string) bool {
	lower := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, text)
	for _, h := range correctionHints {
		if strings.Contains(lower, h) {
			return true
		}
	}
	return false
}

func completedToolPart(part *jsonx.Object) bool {
	st, _ := part.Val("state").(string)
	return st == "done" || st == "output-available"
}

// recipeParts is `m.message.parts || []` as for…of walks it: a string's
// characters have no type, so they count for nothing; any other truthy
// non-array throws in Node.
func recipeParts(msg *jsonx.Object) ([]any, error) {
	v := msg.Val("parts")
	if !jsonx.Truthy(v) {
		return nil, nil
	}
	switch x := v.(type) {
	case []any:
		return x, nil
	case string:
		return nil, nil
	}
	return nil, httpx.DeferBecause("recipes: parts not an array")
}

// partObject is a part as `part.type` reads it: null throws, a primitive
// or an array has no type.
func partObject(p any) (*jsonx.Object, error) {
	if p == nil {
		return nil, httpx.DeferBecause("recipes: null part")
	}
	o, _ := jsonx.AsObject(p)
	return o, nil
}

// computeRecipeSignals is computeThreadSignals: nil when the thread does
// not exist.
func computeRecipeSignals(tx *sql.Tx, threadID string) (*recipeSignals, error) {
	// getThreadWithMessages reads a thread whose turn is running too (its
	// stored rows): an evaluation timed after one turn's end may run while
	// the next streams.
	thread, err := threadshttp.ReadThreadLive(tx, threadID)
	if err != nil || thread == nil {
		return nil, err
	}
	sg := &recipeSignals{threadID: threadID, refKinds: map[string]bool{}}
	list, _ := thread.Val("messages").([]any)
	for _, row := range list {
		m, ok := jsonx.AsObject(row)
		if !ok {
			return nil, httpx.DeferBecause("recipes: row not an object")
		}
		msg, ok := jsonx.AsObject(m.Val("message"))
		if !ok {
			return nil, httpx.DeferBecause("recipes: message not an object")
		}
		parts, err := recipeParts(msg)
		if err != nil {
			return nil, err
		}
		switch msg.Val("role") {
		case "user":
			sg.userTurns++
			text, ok := uiMessageText(msg)
			if !ok {
				return nil, httpx.DeferBecause("recipes: text not a string") // String() of it
			}
			id, _ := m.Val("id").(string)
			slot := id
			if v := m.Val("slotId"); jsonx.Truthy(v) {
				if slot, ok = v.(string); !ok {
					return nil, httpx.DeferBecause("recipes: slot id not a string")
				}
			}
			anchor, ok := clip(text, 60)
			if !ok {
				return nil, httpx.DeferBecause("recipes: anchor cuts a surrogate pair")
			}
			sg.userAnchors = append(sg.userAnchors, recipeAnchor{id, slot, anchor})
			if sg.userTurns > 1 && hasCorrectionHint(text) {
				sg.corrections++
			}
			for _, p := range parts {
				part, err := partObject(p)
				if err != nil {
					return nil, err
				}
				if part == nil || part.Val("type") != "file" {
					continue
				}
				if name, isStr := part.Val("filename").(string); isStr {
					sg.attachments = append(sg.attachments, name)
				}
			}
		case "assistant":
			for _, p := range parts {
				part, err := partObject(p)
				if err != nil {
					return nil, err
				}
				if part == nil {
					continue
				}
				typ, _ := part.Val("type").(string)
				if typ == "dynamic-tool" && completedToolPart(part) {
					var name string
					switch x := part.Val("toolName").(type) {
					case nil:
						name = "tool"
					case string:
						name = x
					case bool:
						name = map[bool]string{true: "true", false: "false"}[x]
					default:
						return nil, httpx.DeferBecause("recipes: tool name not a string") // String() of it
					}
					sg.mcpToolNames = addOrdered(sg.mcpToolNames, name)
					continue
				}
				if !strings.HasPrefix(typ, "tool-") || !completedToolPart(part) {
					continue
				}
				name := typ[len("tool-"):]
				if strings.Contains(name, "__") {
					sg.mcpToolNames = addOrdered(sg.mcpToolNames, name)
				} else {
					sg.toolNames = addOrdered(sg.toolNames, name)
				}
				if name == "Write" || name == "Edit" {
					if in, ok := jsonx.AsObject(part.Val("input")); ok {
						if fp, isStr := in.Val("file_path").(string); isStr {
							sg.filesWritten = append(sg.filesWritten, fp)
						}
					}
				}
			}
		}
	}
	var files []string
	for _, f := range sg.filesWritten {
		files = addOrdered(files, f)
	}
	sg.filesWritten = files
	rows, err := tx.Query(`SELECT "to_kind" FROM "reference_links" WHERE "thread_id" = ? ORDER BY "id" ASC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind any
		if err := rows.Scan(&kind); err != nil {
			return nil, err
		}
		switch k := kind.(type) {
		case nil:
			sg.refKinds[refKindNull] = true
		case string:
			sg.refKinds[k] = true
			if k == "prompt" || k == "snippet" {
				sg.hasRulesRef = true
			}
		case []byte:
			sg.refKinds[string(k)] = true
			if s := string(k); s == "prompt" || s == "snippet" {
				sg.hasRulesRef = true
			}
		default:
			return nil, httpx.DeferBecause("recipes: ref kind a number") // a Set keeps 1 and "1" apart
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sg, nil
}

type recipeSlot struct {
	key, label string
	filled     func(s *recipeSignals) bool
}

type recipe struct {
	id, title, description string
	slots                  []recipeSlot
}

// recipes is RECIPES.
var recipes = []recipe{
	{
		id:          "repeatable-doc-task",
		title:       "可重复的文档/报表任务",
		description: "输入材料 + 多轮口径修正 + 成功产出 —— 可以提取成一个下次直接运行的任务。",
		slots: []recipeSlot{
			{"input", "输入材料（附件或文件引用）", func(s *recipeSignals) bool { return len(s.attachments) > 0 || s.refKinds["file"] }},
			{"rules", "统计/格式口径（修正轮次或规则引用）", func(s *recipeSignals) bool { return s.corrections >= 2 || s.hasRulesRef }},
			{"toolchain", "成功的工具链", func(s *recipeSignals) bool { return len(s.toolNames) > 0 || len(s.mcpToolNames) > 0 }},
			{"output", "最终产出（写出的文件）", func(s *recipeSignals) bool { return len(s.filesWritten) > 0 }},
		},
	},
	{
		id:          "mcp-pipeline",
		title:       "固定的 MCP 处理流程",
		description: "外部工具（MCP）+ 固定格式产出 —— 可以提取成放入新材料即可复跑的流程。",
		slots: []recipeSlot{
			{"material", "输入材料", func(s *recipeSignals) bool {
				return len(s.attachments) > 0 || s.refKinds["file"] || s.refKinds["snippet"]
			}},
			{"mcp", "成功的 MCP 工具调用", func(s *recipeSignals) bool { return len(s.mcpToolNames) > 0 }},
			{"output", "固定格式产出", func(s *recipeSignals) bool { return len(s.filesWritten) > 0 }},
		},
	},
	{
		id:          "thread-to-workflow",
		title:       "把这次对话提炼成工作流",
		description: "这条线程已经跑通了一件多步骤的事 —— 可以提炼成 Skill/工作流，下次一句话复用。",
		slots: []recipeSlot{
			{"depth", "足够的来回打磨（≥5 个用户回合）", func(s *recipeSignals) bool { return s.userTurns >= 5 }},
			{"work", "实际产出（文件或多种工具）", func(s *recipeSignals) bool {
				return len(s.filesWritten) > 0 || len(s.toolNames)+len(s.mcpToolNames) >= 3
			}},
			{"materials", "沉淀的材料（引用过的对象）", func(s *recipeSignals) bool { return len(s.refKinds) > 0 }},
		},
	},
}

type recipeText struct {
	title, description string
	slots              map[string]string
}

func recipeLanguage(language string) string {
	l := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(language), "_", "-"))
	switch {
	case strings.HasPrefix(l, "zh"):
		return "zh"
	case strings.HasPrefix(l, "ja"):
		return "ja"
	case strings.HasPrefix(l, "ko"):
		return "ko"
	case strings.HasPrefix(l, "ru"):
		return "ru"
	case strings.HasPrefix(l, "tr"):
		return "tr"
	case strings.HasPrefix(l, "vi"):
		return "vi"
	case l == "":
		return "zh"
	default:
		return "en"
	}
}

func recipeTexts(language string) map[string]recipeText {
	switch recipeLanguage(language) {
	case "en":
		return map[string]recipeText{
			"repeatable-doc-task": {"Repeatable document/report task", "Input materials + several rule corrections + a successful result — extract it into a task that can run directly next time.", map[string]string{"input": "Input materials (attachments or file references)", "rules": "Calculation/format rules (correction rounds or rule references)", "toolchain": "Successful toolchain", "output": "Final output (written files)"}},
			"mcp-pipeline":        {"Fixed MCP processing flow", "External tools (MCP) + fixed-format output — extract it into a flow that can rerun when new materials are provided.", map[string]string{"material": "Input materials", "mcp": "Successful MCP tool calls", "output": "Fixed-format output"}},
			"thread-to-workflow":  {"Extract this conversation into a workflow", "This thread has completed a multi-step task — extract it as a Skill/workflow that can be reused with one sentence next time.", map[string]string{"depth": "Enough back-and-forth refinement (≥5 user turns)", "work": "Actual output (files or multiple tools)", "materials": "Collected materials (referenced objects)"}},
		}
	case "ja":
		return map[string]recipeText{
			"repeatable-doc-task": {"繰り返せる文書／レポート作業", "入力資料 + 複数回の基準修正 + 成果物 —— 次回から直接実行できるタスクとして抽出できます。", map[string]string{"input": "入力資料（添付またはファイル参照）", "rules": "集計／書式の基準（修正回数またはルール参照）", "toolchain": "成功したツールチェーン", "output": "最終成果物（書き出したファイル）"}},
			"mcp-pipeline":        {"固定の MCP 処理フロー", "外部ツール（MCP）+ 固定形式の成果物 —— 新しい資料を入れるだけで再実行できるフローとして抽出できます。", map[string]string{"material": "入力資料", "mcp": "成功した MCP ツール呼び出し", "output": "固定形式の成果物"}},
			"thread-to-workflow":  {"この会話をワークフローに抽出", "このスレッドでは複数ステップの作業が完了しています —— 次回一言で再利用できる Skill／ワークフローとして抽出できます。", map[string]string{"depth": "十分な往復のブラッシュアップ（ユーザーの発話 5 回以上）", "work": "実際の成果物（ファイルまたは複数のツール）", "materials": "蓄積した資料（参照したオブジェクト）"}},
		}
	case "ko":
		return map[string]recipeText{
			"repeatable-doc-task": {"반복 가능한 문서/보고서 작업", "입력 자료 + 여러 차례 기준 수정 + 성공적인 결과물 —— 다음에 바로 실행할 수 있는 작업으로 추출할 수 있어요.", map[string]string{"input": "입력 자료(첨부 파일 또는 파일 참조)", "rules": "통계/서식 기준(수정 회차 또는 규칙 참조)", "toolchain": "성공한 툴체인", "output": "최종 결과물(작성된 파일)"}},
			"mcp-pipeline":        {"고정된 MCP 처리 흐름", "외부 툴(MCP) + 고정 형식 결과물 —— 새 자료를 넣기만 하면 다시 실행할 수 있는 흐름으로 추출할 수 있어요.", map[string]string{"material": "입력 자료", "mcp": "성공한 MCP 툴 호출", "output": "고정 형식 결과물"}},
			"thread-to-workflow":  {"이 대화를 워크플로로 추출", "이 스레드에서 여러 단계의 작업이 완료됐어요 —— 다음에 한마디로 다시 쓸 skill/워크플로로 추출할 수 있어요.", map[string]string{"depth": "충분한 반복 개선(사용자 turn 5회 이상)", "work": "실제 결과물(파일 또는 여러 툴)", "materials": "정리된 자료(참조한 객체)"}},
		}
	case "ru":
		return map[string]recipeText{
			"repeatable-doc-task": {"Повторяемая работа с документами/отчётами", "Входные материалы + несколько уточнений правил + успешный результат — можно извлечь в задачу для запуска в следующий раз.", map[string]string{"input": "Входные материалы (вложения или ссылки на файлы)", "rules": "Правила подсчёта/формата (уточнения или ссылки на правила)", "toolchain": "Успешная цепочка инструментов", "output": "Итоговый результат (созданные файлы)"}},
			"mcp-pipeline":        {"Фиксированный процесс MCP", "Внешние инструменты (MCP) + результат в фиксированном формате — можно извлечь в процесс, который повторно запускается с новыми материалами.", map[string]string{"material": "Входные материалы", "mcp": "Успешный вызов инструмента MCP", "output": "Результат в фиксированном формате"}},
			"thread-to-workflow":  {"Извлечь этот разговор в рабочий процесс", "В этой ветке успешно выполнена многоэтапная задача — её можно извлечь как Skill/рабочий процесс и использовать снова одной фразой.", map[string]string{"depth": "Достаточно итераций улучшения (≥5 ходов пользователя)", "work": "Практический результат (файлы или несколько инструментов)", "materials": "Собранные материалы (использованные объекты)"}},
		}
	case "tr":
		return map[string]recipeText{
			"repeatable-doc-task": {"Tekrarlanabilir belge/rapor görevi", "Girdi malzemeleri + birden çok kural düzeltmesi + başarılı çıktı — bir sonraki çalıştırmada doğrudan kullanılacak göreve dönüştürülebilir.", map[string]string{"input": "Girdi malzemeleri (ekler veya dosya referansları)", "rules": "Hesaplama/biçim kuralları (düzeltmeler veya kural referansları)", "toolchain": "Başarılı araç zinciri", "output": "Son çıktı (oluşturulan dosya)"}},
			"mcp-pipeline":        {"Sabit MCP işleme akışı", "Harici araçlar (MCP) + sabit biçimli çıktı — yeni malzemeler verilince yeniden çalıştırılacak bir akışa dönüştürülebilir.", map[string]string{"material": "Girdi malzemeleri", "mcp": "Başarılı MCP araç çağrısı", "output": "Sabit biçimli çıktı"}},
			"thread-to-workflow":  {"Bu konuşmayı iş akışına çıkar", "Bu iş parçacığında çok adımlı bir iş tamamlandı — bir sonraki sefer tek cümleyle kullanılacak Skill/iş akışına dönüştürülebilir.", map[string]string{"depth": "Yeterli yinelemeli iyileştirme (≥5 kullanıcı turu)", "work": "Gerçek çıktı (dosya veya birden çok araç)", "materials": "Biriktirilmiş malzemeler (başvurulan nesneler)"}},
		}
	case "vi":
		return map[string]recipeText{
			"repeatable-doc-task": {"Tác vụ tài liệu/báo cáo có thể lặp lại", "Tài liệu đầu vào + nhiều vòng sửa quy tắc + đầu ra thành công —— có thể trích xuất thành tác vụ chạy trực tiếp lần sau.", map[string]string{"input": "Tài liệu đầu vào (tệp đính kèm hoặc tham chiếu tệp)", "rules": "Quy tắc thống kê/định dạng (vòng sửa hoặc tham chiếu quy tắc)", "toolchain": "Chuỗi công cụ thành công", "output": "Đầu ra cuối (tệp đã ghi)"}},
			"mcp-pipeline":        {"Quy trình xử lý MCP cố định", "Công cụ bên ngoài (MCP) + đầu ra định dạng cố định —— có thể trích xuất thành quy trình chạy lại khi đưa tài liệu mới vào.", map[string]string{"material": "Tài liệu đầu vào", "mcp": "Lời gọi công cụ MCP thành công", "output": "Đầu ra định dạng cố định"}},
			"thread-to-workflow":  {"Trích xuất cuộc trò chuyện này thành quy trình", "Luồng này đã hoàn thành một việc nhiều bước —— có thể trích xuất thành Skill/quy trình để dùng lại bằng một câu lần sau.", map[string]string{"depth": "Đủ số vòng hoàn thiện (≥5 lượt người dùng)", "work": "Đầu ra thực tế (tệp hoặc nhiều công cụ)", "materials": "Tài liệu đã tích lũy (đối tượng đã tham chiếu)"}},
		}
	default:
		return map[string]recipeText{
			"repeatable-doc-task": {"可重复的文档/报表任务", "输入材料 + 多轮口径修正 + 成功产出 —— 可以提取成一个下次直接运行的任务。", map[string]string{"input": "输入材料（附件或文件引用）", "rules": "统计/格式口径（修正轮次或规则引用）", "toolchain": "成功的工具链", "output": "最终产出（写出的文件）"}},
			"mcp-pipeline":        {"固定的 MCP 处理流程", "外部工具（MCP）+ 固定格式产出 —— 可以提取成放入新材料即可复跑的流程。", map[string]string{"material": "输入材料", "mcp": "成功的 MCP 工具调用", "output": "固定格式产出"}},
			"thread-to-workflow":  {"把这次对话提炼成工作流", "这条线程已经跑通了一件多步骤的事 —— 可以提炼成 Skill/工作流，下次一句话复用。", map[string]string{"depth": "足够的来回打磨（≥5 个用户回合）", "work": "实际产出（文件或多种工具）", "materials": "沉淀的材料（引用过的对象）"}},
		}
	}
}

func localizedRecipes(language string) []recipe {
	texts := recipeTexts(language)
	out := make([]recipe, len(recipes))
	copy(out, recipes)
	for i := range out {
		out[i].slots = slices.Clone(recipes[i].slots)
		text, ok := texts[out[i].id]
		if !ok {
			continue
		}
		out[i].title, out[i].description = text.title, text.description
		for j := range out[i].slots {
			if label, ok := text.slots[out[i].slots[j].key]; ok {
				out[i].slots[j].label = label
			}
		}
	}
	return out
}

type promptText struct {
	intro, materials, session, anchor, output, mcp, tools, requirements string
}

func userMessageLabel(language string) string {
	switch recipeLanguage(language) {
	case "en":
		return "User message"
	case "ja":
		return "ユーザーメッセージ"
	case "ko":
		return "사용자 메시지"
	case "ru":
		return "Сообщение пользователя"
	case "tr":
		return "Kullanıcı mesajı"
	case "vi":
		return "Tin nhắn người dùng"
	default:
		return "用户消息"
	}
}

func promptForLanguage(language string) promptText {
	switch recipeLanguage(language) {
	case "en":
		return promptText{"Extract the already-working “%s” in this thread into a reusable, traceable object (using the alchemy skill).", "Materials:", "- This conversation @", "- Key turn @", "- Output files: ", "- MCP tools used: ", "- Tools used: ", "Requirements: first read the referenced turns above to restore the conventions and workflow; choose the most suitable form (Skill / scheduled task / Agent / plan template) and create it directly; give it a task-appropriate name; after creating it, provide the object's alma:// reference and explain how to use it with one sentence next time."}
	case "ja":
		return promptText{"このスレッドで完了した「%s」を、再利用可能で追跡可能なオブジェクトとして抽出してください（alchemy スキルを使用）。", "資料：", "- この会話 @", "- 重要な往復 @", "- 出力ファイル: ", "- 使用した MCP ツール: ", "- 使用したツール: ", "要件：上の参照された往復を先に読み、基準と手順を復元してください。最適な形（Skill / 定期タスク / Agent / 計画テンプレート）を選んで直接作成し、タスクに合う名前を付けてください。作成後、オブジェクトの alma:// 参照と次回に一言で使う方法を示してください。"}
	case "ko":
		return promptText{"이 스레드에서 완료한 \"%s\"을(를) 재사용 가능하고 추적할 수 있는 객체로 추출해 주세요(alchemy skill 사용).", "자료:", "- 이 대화 @", "- 핵심 turn @", "- 결과 파일: ", "- 사용한 MCP 툴: ", "- 사용한 툴: ", "요구 사항: 위에서 인용한 turn을 먼저 읽고 기준과 흐름을 복원하세요. 가장 알맞은 형태(Skill / 예약 작업 / 에이전트 / 계획 템플릿)를 골라 직접 만들고, 작업에 맞는 이름을 지으세요. 만든 뒤 객체의 alma:// 참조와 다음에 한 문장으로 사용하는 방법을 알려 주세요."}
	case "ru":
		return promptText{"Извлеките уже выполненный в этой ветке процесс «%s» в пригодный для повторного использования и отслеживаемый объект (с помощью навыка alchemy).", "Материалы:", "- Этот разговор @", "- Ключевой ход @", "- Файлы результата: ", "- Использованные инструменты MCP: ", "- Использованные инструменты: ", "Требования: сначала прочитайте указанные выше ходы, чтобы восстановить правила и процесс; выберите подходящую форму (Skill / запланированная задача / Agent / шаблон плана) и создайте её; дайте имя по задаче; после создания укажите ссылку alma:// на объект и объясните, как использовать его в следующий раз одной фразой."}
	case "tr":
		return promptText{"Bu iş parçacığında tamamlanan “%s” sürecini yeniden kullanılabilir ve izlenebilir bir nesne olarak çıkarın (alchemy becerisini kullanın).", "Malzemeler:", "- Bu konuşma @", "- Önemli tur @", "- Çıktı dosyaları: ", "- Kullanılan MCP araçları: ", "- Kullanılan araçlar: ", "Gereksinimler: önce yukarıdaki referans verilen turları okuyup kuralları ve akışı yeniden oluşturun; en uygun biçimi (Skill / zamanlanmış görev / Agent / plan şablonu) seçip doğrudan oluşturun; göreve uygun bir ad verin; oluşturduktan sonra nesnenin alma:// referansını verin ve bir sonraki sefer tek cümleyle nasıl kullanılacağını açıklayın."}
	case "vi":
		return promptText{"Hãy trích xuất “%s” đã hoàn tất trong luồng này thành một đối tượng có thể tái sử dụng và truy vết (dùng kỹ năng alchemy).", "Tài liệu:", "- Cuộc trò chuyện này @", "- Lượt trao đổi chính @", "- Tệp đầu ra: ", "- Công cụ MCP đã dùng: ", "- Công cụ đã dùng: ", "Yêu cầu: trước hết đọc các lượt được tham chiếu ở trên để khôi phục quy tắc và quy trình; chọn dạng phù hợp nhất (Skill / tác vụ định kỳ / Agent / mẫu kế hoạch) và tạo trực tiếp; đặt tên phù hợp với tác vụ; sau khi tạo, đưa tham chiếu alma:// của đối tượng và giải thích cách dùng bằng một câu vào lần sau."}
	default:
		return promptText{"请把这条线程里已经跑通的「%s」提取成一个可复用、可追溯的对象（用 alchemy 炼丹炉技能）。", "材料：", "- 本次会话 @", "- 关键回合 @", "- 产出文件: ", "- 用到的 MCP 工具: ", "- 用到的工具: ", "要求：先读取上面引用的回合还原口径与流程；选择最合适的形态（Skill / 定时任务 / Agent / 计划模板）并直接创建；名字用中文、贴合任务；创建完成后给出对象的 alma:// 引用,并说明下次如何一句话使用。"}
	}
}

// sanitizeReferenceLabel is core.ts sanitizeReferenceLabel; ok=false for
// a cut through a surrogate pair.
func sanitizeReferenceLabel(in string) (string, bool) {
	s := strings.Map(func(r rune) rune {
		switch r {
		case '[', ']', '(', ')':
			return ' '
		}
		return r
	}, in)
	// [\r\n\t]+ → ' ' is part of the \s+ collapse.
	cleaned := jsonx.TrimJS(collapseSpace(s))
	if cleaned == "" {
		return "untitled", true
	}
	if len16(cleaned) <= maxReferenceLabel {
		return cleaned, true
	}
	head, cut := slice16(cleaned, maxReferenceLabel-1)
	if cut {
		return "", false
	}
	return trimEndJS(head) + "…", true
}

func firstN(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

// buildExtractPrompt is buildExtractPrompt.
func buildExtractPrompt(rc *recipe, sg *recipeSignals, thread *jsonx.Object, language string) (string, error) {
	title := ""
	if v := thread.Val("title"); jsonx.Truthy(v) {
		var isStr bool
		if title, isStr = v.(string); !isStr {
			return "", httpx.DeferBecause("recipes: title not a string")
		}
	}
	label, ok := sanitizeReferenceLabel(title)
	if !ok {
		return "", httpx.DeferBecause("recipes: title label")
	}
	pt := promptForLanguage(language)
	materials := []string{pt.session + "[" + label + "](" + FormatURI("thread", sg.threadID) + ")"}
	for _, a := range firstAnchors(sg.userAnchors, 4) {
		short, ok := clip(a.text, 30)
		if !ok {
			return "", httpx.DeferBecause("recipes: anchor cuts a surrogate pair")
		}
		if short == "" {
			short = userMessageLabel(language)
		}
		if label, ok = sanitizeReferenceLabel(short); !ok {
			return "", httpx.DeferBecause("recipes: anchor label")
		}
		materials = append(materials, pt.anchor+"["+label+"]("+FormatURI("thread", sg.threadID, "message", a.slotID)+")")
	}
	if len(sg.filesWritten) > 0 {
		materials = append(materials, pt.output+strings.Join(firstN(sg.filesWritten, 5), ", "))
	}
	if len(sg.mcpToolNames) > 0 {
		materials = append(materials, pt.mcp+strings.Join(firstN(sg.mcpToolNames, 6), ", "))
	}
	if len(sg.toolNames) > 0 {
		materials = append(materials, pt.tools+strings.Join(firstN(sg.toolNames, 8), ", "))
	}
	lines := []string{fmt.Sprintf(pt.intro, rc.title), "", pt.materials}
	lines = append(lines, materials...)
	lines = append(lines, "", pt.requirements)
	return strings.Join(lines, "\n"), nil
}

func firstAnchors(list []recipeAnchor, n int) []recipeAnchor {
	if len(list) > n {
		return list[:n]
	}
	return list
}

// readyRecipe is a fresh or open ReadyRecipe, with its id for the marks.
type readyRecipe struct {
	id  string
	obj *jsonx.Object
}

// evaluateRecipes is evaluateRecipes inside tx.
func evaluateRecipes(tx *sql.Tx, threadID, language string) (fresh, open []readyRecipe, all []any, err error) {
	sg, err := computeRecipeSignals(tx, threadID)
	if err != nil {
		return nil, nil, nil, err
	}
	thread, err := threadshttp.ThreadRow(tx, threadID)
	if err != nil {
		return nil, nil, nil, err
	}
	all = []any{}
	if sg == nil || thread == nil {
		return nil, nil, all, nil
	}
	// (thread.metadata)?.recipeState ?? {}, then state[recipe.id]: only an
	// object has the recipes' (non-index) keys.
	var state *jsonx.Object
	if meta, ok := jsonx.AsObject(thread.Val("metadata")); ok {
		state, _ = jsonx.AsObject(meta.Val("recipeState"))
	}
	localized := localizedRecipes(language)
	for i := range localized {
		rc := &localized[i]
		slots := make([]any, len(rc.slots))
		every := true
		for j, sl := range rc.slots {
			f := sl.filled(sg)
			every = every && f
			slots[j] = obj("key", sl.key, "label", sl.label, "filled", f)
		}
		all = append(all, obj("id", rc.id, "title", rc.title, "slots", slots))
		if !every {
			continue
		}
		prompt, err := buildExtractPrompt(rc, sg, thread, language)
		if err != nil {
			return nil, nil, nil, err
		}
		ready := readyRecipe{rc.id, obj("id", rc.id, "title", rc.title, "description", rc.description, "slots", slots, "extractPrompt", prompt)}
		var st any
		if state != nil {
			st = state.Val(rc.id)
		}
		if st == "dismissed" || st == "extracted" {
			continue
		}
		open = append(open, ready)
		if !jsonx.Truthy(st) {
			fresh = append(fresh, ready)
		}
	}
	return fresh, open, all, nil
}

// recipeRuntime is scheduleRecipeEvaluation's pendingEval set; mu keeps
// one evaluation at a time, as on Node's event loop.
type recipeRuntime struct {
	mu      sync.Mutex
	pending map[string]bool
	eval    sync.Mutex
}

var recipeRT = &recipeRuntime{pending: map[string]bool{}}

// RecipesTurnEnd is the turn-end entry of Go's hub (Node idle): what
// Node's gate posts to RecipesNodePath.
func (s *Service) RecipesTurnEnd(threadID string) { s.scheduleRecipes(threadID) }

// scheduleRecipes is scheduleRecipeEvaluation: one evaluation per thread
// 250 ms after the first turn end that asked for it.
func (s *Service) scheduleRecipes(threadID string) {
	recipeRT.mu.Lock()
	if recipeRT.pending[threadID] {
		recipeRT.mu.Unlock()
		return
	}
	recipeRT.pending[threadID] = true
	recipeRT.mu.Unlock()
	time.AfterFunc(recipeDelay, func() {
		recipeRT.mu.Lock()
		delete(recipeRT.pending, threadID)
		recipeRT.mu.Unlock()
		s.runRecipes(threadID)
	})
}

// runRecipes is the timer's body: every fresh recipe is marked notified
// and announced with recipe_ready. The evaluation and its marks share one
// transaction (Node runs them in one tick); the frames follow the commit,
// in order. Where Go cannot reproduce it, Node runs the same body.
func (s *Service) runRecipes(threadID string) {
	recipeRT.eval.Lock()
	defer recipeRT.eval.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var fresh []readyRecipe
	err := errDefer
	if db := s.db(); db != nil && threadshttp.RepairForRead(ctx, db, threadID) == nil {
		// computeThreadSignals' getThreadWithMessages writes its repairs
		// first; one Go cannot make leaves the whole run to Node.
		err = threadshttp.WriteTx(ctx, db, func(tx *sql.Tx) error {
			var err error
			if fresh, _, _, err = evaluateRecipes(tx, threadID, ""); err != nil {
				return err
			}
			for _, rc := range fresh {
				if err := threadshttp.MarkRecipeState(tx, threadID, rc.id, "notified"); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		log.Printf("[recipes] thread %s: not evaluated in Go: %v", threadID, err)
		s.recipesInNode(ctx, threadID)
		return
	}
	for _, rc := range fresh {
		s.effect(nil, "recipe_ready", obj("threadId", threadID, "recipe", rc.obj)) //nolint:errcheck // logged
	}
	if len(fresh) > 0 {
		log.Printf("[recipes] thread %s: %d recipe(s) ready, evaluated in Go", threadID, len(fresh))
	}
}

// recipesInNode runs the evaluation in Node (threads-rt "recipes-eval").
func (s *Service) recipesInNode(ctx context.Context, threadID string) {
	if s.Bridge == nil {
		log.Printf("[recipes] thread %s: no Node bridge for the evaluation", threadID)
		return
	}
	if _, err := s.Bridge.ThreadsRT(ctx, obj("op", "recipes-eval", "threadId", threadID)); err != nil {
		log.Printf("[recipes] thread %s: Node evaluation: %v", threadID, err)
		return
	}
	log.Printf("[recipes] thread %s: evaluated in Node", threadID)
}

// ServeRecipesNode answers Node's POST /__alma_go/recipes-node:
// {op:'turn-end', threadId} is scheduleRecipeEvaluation.
func (s *Service) ServeRecipesNode(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v, err := jsonx.Parse(data)
	o, ok := jsonx.AsObject(v)
	if err != nil || !ok || o.Val("op") != "turn-end" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	threadID, ok := o.Val("threadId").(string)
	if !ok {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	s.scheduleRecipes(threadID)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

// GET /api/refs/recipes
func (s *Service) getRecipes(w http.ResponseWriter, r *http.Request, _ []byte, _ bool) error {
	v, ok := query(r)
	if !ok {
		return httpx.DeferBecause("bad query")
	}
	threadID, _ := qstr(v, "threadId")
	if threadID == "" {
		httpx.Error(w, r, 400, "threadId is required")
		return nil
	}
	if !RecipesEnabled() {
		return httpx.DeferBecause("recipes in Node")
	}
	db := s.db()
	if db == nil {
		return httpx.DeferBecause("no db")
	}
	if err := threadshttp.RepairForRead(r.Context(), db, threadID); err != nil {
		return recipeDefer(err, "repair") // a repair only Node's read makes
	}
	language, _ := qstr(v, "lang")
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		return httpx.DeferBecause("db begin")
	}
	defer tx.Rollback() //nolint:errcheck
	_, open, all, err := evaluateRecipes(tx, threadID, language)
	if err != nil {
		return recipeDefer(err, "read error") // Node's 500 text, or its repairing read
	}
	list := make([]any, len(open))
	for i, rc := range open {
		list[i] = rc.obj
	}
	httpx.JSON(w, r, 200, obj("threadId", threadID, "open", list, "all", all))
	return nil
}

// POST /api/refs/recipes/state
func (s *Service) recipeState(w http.ResponseWriter, r *http.Request, body []byte, over bool) error {
	b, ok := httpx.JSONBody(r, body, over)
	if !ok {
		return httpx.DeferBecause("bad body")
	}
	st, _ := b.Val("state").(string)
	if !jsonx.Truthy(b.Val("threadId")) || !jsonx.Truthy(b.Val("recipeId")) || (st != "dismissed" && st != "extracted") {
		httpx.Error(w, r, 400, "threadId, recipeId and state (dismissed|extracted) are required")
		return nil
	}
	threadID, ok1 := b.Val("threadId").(string)
	recipeID, ok2 := b.Val("recipeId").(string)
	if !RecipesEnabled() {
		return httpx.DeferBecause("recipes in Node")
	}
	if !ok1 || !ok2 {
		return httpx.DeferBecause("id not a string") // coerced in Node
	}
	db := s.db()
	if db == nil {
		return httpx.DeferBecause("no db")
	}
	recipeRT.eval.Lock()
	defer recipeRT.eval.Unlock()
	err := threadshttp.WriteTx(r.Context(), db, func(tx *sql.Tx) error {
		return threadshttp.MarkRecipeState(tx, threadID, recipeID, st)
	})
	if err != nil {
		return recipeDefer(err, "write error")
	}
	httpx.JSON(w, r, 200, obj("ok", true))
	return nil
}

// recipeDefer leaves a recipes route to Node with err's own why, else
// other (G451: "proxy GET /api/refs/recipes" woke Node saying nothing).
func recipeDefer(err error, other string) error {
	if why := httpx.DeferWhy(err); why != "" {
		return httpx.DeferBecause(why)
	}
	return httpx.DeferBecause(other)
}
