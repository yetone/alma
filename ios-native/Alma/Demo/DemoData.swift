// What the demo's made-up computer has on it: chats, coding agents, a
// board, a day of work. Invented people, projects and numbers, in English
// or Chinese by the app's language.

import Foundation

enum DemoData {
    static let mainThread = "demo-alma"
    static let model = "demo:alma-demo"

    static var chinese: Bool { Bundle.main.preferredLocalizations.first?.hasPrefix("zh") == true }
    static func t(_ en: String, _ zh: String) -> String { chinese ? zh : en }
    private static func s(_ en: String, _ zh: String) -> JSONValue { .string(t(en, zh)) }

    static func iso(_ d: Date) -> String { d.formatted(Date.ISO8601FormatStyle(includingFractionalSeconds: true)) }
    static func ms(_ d: Date) -> JSONValue { .number((d.timeIntervalSince1970 * 1000).rounded()) }
    private static func ago(_ minutes: Double) -> Date { .now.addingTimeInterval(-minutes * 60) }

    // MARK: The computer

    /// The features a made-up computer can't serve are left out, as a
    /// person leaves them out in Settings → Features to show.
    static let hiddenFeatures: [Feature] = [
        .inbox, .bots, .legion, .goals, .permissionMode, .scheduledSend, .promptOptimize, .sideChat, .ship,
        .git, .terminal, .browser, .outputs, .simulator,
    ]

    static var settings: JSONValue {
        [
            "chat": ["defaultModel": .string(model)],
            "general": ["herdrEnabled": true, "almaEnabled": true, "hiddenFeatures": .array(hiddenFeatures.map { .string($0.rawValue) })],
            "ui": [:],
        ]
    }

    static var models: JSONValue {
        [["providerId": "demo", "providerName": s("Demo", "演示"), "id": "alma-demo", "name": "Alma", "providerType": "demo",
          "capabilities": ["vision": true]]]
    }

    static var labels: JSONValue {
        [
            ["id": "work", "name": s("Work", "工作"), "color": "#5B8DEF", "sortOrder": 0],
            ["id": "home", "name": s("Home", "生活"), "color": "#4FB286", "sortOrder": 1],
        ]
    }

    static let workspaces: JSONValue = [
        ["id": "trailmap", "name": "trailmap", "path": "/Users/demo/trailmap", "threadCount": 1],
        ["id": "storefront", "name": "storefront", "path": "/Users/demo/storefront", "threadCount": 1],
    ]

    // MARK: Chats

    struct Chat {
        var id: String
        var title: String
        var minutes: Double
        var workspace: String?
        var label: String?
        var pinned = false
        /// The person's words and Alma's, in turn.
        var turns: [String]
    }

    static var chats: [Chat] {
        [
            Chat(id: mainThread, title: "Alma", minutes: 12, turns: [
                t("What's on today?", "今天有什么安排？"),
                t("Two things need you:\n\n- **Storefront** · an agent asks which checkout layout to keep.\n- **Trailmap** · an agent wants to run a migration on staging.\n\nThe design review moved to 11:00, and the train to Kyoto leaves at 17:03 from platform 14.",
                  "有两件事等你处理：\n\n- **Storefront**：一个编程助手在问结账页保留哪种布局。\n- **Trailmap**：一个编程助手想在测试环境执行数据库迁移。\n\n设计评审改到了 11:00，去京都的火车 17:03 从 14 号站台发车。"),
            ]),
            Chat(id: "demo-kyoto", title: t("Two days in Kyoto", "京都两日行程"), minutes: 47, label: "home", pinned: true, turns: [
                t("Plan two easy days in Kyoto for two people. We like gardens and small coffee shops, and don't want to rush.",
                  "帮我安排两个人在京都轻松玩两天。我们喜欢庭园和小咖啡馆，不想赶路。"),
                t("Here is a slow plan, with one garden each morning before the crowds.\n\n| | Day 1 · East | Day 2 · West |\n|---|---|---|\n| Morning | Nanzen-in garden | Moss garden (book ahead) |\n| Lunch | Soba near Okazaki | Tofu by the river |\n| Afternoon | Philosopher's Path | Arashiyama, on foot |\n| Evening | Kamo river walk | Early train home |\n\n**Before you go**\n\n1. The moss garden takes bookings only, so do that first.\n2. Buses are slow after 16:00. Take the subway back.\n3. Most small coffee shops close on Wednesday.\n\nWant me to put this in your calendar?",
                  "这是一份不赶路的安排，每天早上人少的时候先去一个庭园。\n\n| | 第一天 · 东边 | 第二天 · 西边 |\n|---|---|---|\n| 上午 | 南禅院庭园 | 苔庭（需要预约） |\n| 午饭 | 冈崎附近的荞麦面 | 河边的豆腐料理 |\n| 下午 | 哲学之道 | 步行逛岚山 |\n| 晚上 | 鸭川散步 | 早一点坐车回家 |\n\n**出发前**\n\n1. 苔庭只接受预约，先把它订好。\n2. 16:00 以后公交很慢，回程坐地铁。\n3. 多数小咖啡馆周三休息。\n\n要我把这些加进日历吗？"),
            ]),
            Chat(id: "demo-sync", title: t("How should offline sync work?", "离线同步该怎么做？"), minutes: 130, workspace: "trailmap", label: "work", turns: [
                t("Hikers lose signal for hours. How should Trailmap save their notes and merge them later?",
                  "徒步的人常常几个小时没有信号。Trailmap 应该怎样保存笔记，之后再合并？"),
                t("Keep every edit on the phone first, and treat the network as something that comes and goes.\n\n```swift\nstruct Edit: Codable {\n    let id: UUID\n    let note: Note.ID\n    let at: Date\n    let change: Change\n}\n```\n\n- **Save:** append an `Edit` to a local log. The page reads from the phone, so it is never waiting.\n- **Send:** when there is signal, send what the server hasn't seen, oldest first.\n- **Merge:** the same field edited twice keeps the later one. Text keeps both versions and marks them.\n\nThe log also gives you undo for free.",
                  "每次修改先存在手机上，把网络当成时有时无的东西。\n\n```swift\nstruct Edit: Codable {\n    let id: UUID\n    let note: Note.ID\n    let at: Date\n    let change: Change\n}\n```\n\n- **保存**：把一条 `Edit` 追加到本地日志。页面直接读手机上的数据，不用等网络。\n- **发送**：有信号时，按先后顺序发送服务器还没收到的修改。\n- **合并**：同一个字段改了两次，保留后一次；正文保留两个版本并做标记。\n\n有了这份日志，撤销功能也顺便有了。"),
            ]),
            Chat(id: "demo-copy", title: t("Checkout page wording", "结账页文案"), minutes: 330, workspace: "storefront", label: "work", turns: [
                t("Make this shorter and friendlier: \"Your payment could not be processed at this time. Please verify your information and attempt the transaction again.\"",
                  "把这句话改得短一点、友好一点：“您的付款目前无法处理，请核对您的信息后重新尝试交易。”"),
                t("> That payment didn't go through. Check the card number and try again.\n\nIt says what happened, then the one thing to do. If you know the reason, name it: \"This card has expired.\"",
                  "> 付款没有成功。请检查卡号，然后再试一次。\n\n先说发生了什么，再说要做的那一件事。如果知道原因，就直接写出来，比如“这张卡已过期”。"),
            ]),
            Chat(id: "demo-bread", title: t("Why is my bread so dense?", "面包为什么这么硬？"), minutes: 1500, label: "home", turns: [
                t("My sourdough comes out dense every time. What should I change first?", "我做的酸面包每次都很硬实，应该先改哪一步？"),
                t("Give the first rise more time. Dense bread with small, tight holes is almost always under-proofed.\n\nWait until the dough has grown by about half and jiggles when you move the bowl. In a 20 °C kitchen that can take 8 hours or more.",
                  "先延长第一次发酵的时间。面包又硬又密、气孔很小，多半是发酵不够。\n\n等面团涨大约一半、晃动碗时会轻轻抖动再继续。厨房 20 °C 时，可能需要 8 个小时以上。"),
            ]),
            Chat(id: "demo-words", title: t("Words from today's reading", "今天读到的生词"), minutes: 2980, label: "home", turns: [
                t("Explain \"serendipity\" with one example.", "用一个例子解释 serendipity。"),
                t("**Serendipity** is finding something good without looking for it.\n\n*\"By pure serendipity, the wrong train took us to the best noodle shop of the trip.\"*",
                  "**Serendipity** 指没有刻意去找，却碰巧遇到了好东西。\n\n*“By pure serendipity, the wrong train took us to the best noodle shop of the trip.”*\n\n坐错了车，却碰巧找到了这趟旅行里最好吃的面馆。"),
            ]),
        ]
    }

    static func row(_ c: Chat) -> JSONValue {
        var meta: [String: JSONValue] = [:]
        if let l = c.label { meta["labelIds"] = [.string(l)] }
        var o: [String: JSONValue] = [
            "id": .string(c.id), "title": .string(c.title), "model": .string(model), "isGenerating": false, "isFavorited": .bool(c.pinned),
            "createdAt": .string(iso(ago(c.minutes + 5))), "updatedAt": .string(iso(ago(c.minutes))), "metadata": .object(meta),
        ]
        if let w = c.workspace { o["workspaceId"] = .string(w) }
        return .object(o)
    }

    static func messages(_ c: Chat) -> [JSONValue] {
        c.turns.enumerated().map { i, text in
            message(id: "\(c.id)-\(i)", thread: c.id, role: i % 2 == 0 ? "user" : "assistant", text: text,
                    at: ago(c.minutes + Double(c.turns.count - 1 - i) * 0.5))
        }
    }

    static func message(id: String, thread: String, role: String, text: String?, at: Date = .now, metadata: [String: JSONValue] = [:]) -> JSONValue {
        ["id": .string(id), "threadId": .string(thread), "createdAt": .string(iso(at)), "metadata": .object(metadata),
         "message": ["id": .string(id), "role": .string(role), "parts": .array(text.map { [["type": "text", "text": .string($0)]] } ?? [])]]
    }

    /// Said to whatever is sent: what this is, and what it would be.
    static var reply: String {
        t("This is the demo, so no model read your message and nothing left this device.\n\nWith your own computer paired, Alma answers here with the model you chose, and it can use the files and tools on that computer.\n\nMeanwhile, look around:\n\n- **herdr** · answer a coding agent's question or approve its command.\n- **Today** · what ran for you, and what waits for you.\n- **Boards** · move a card, or start one.",
          "这是演示模式：没有模型读取你的消息，也没有任何内容离开这台设备。\n\n和你自己的电脑配对后，Alma 会用你选择的模型在这里回答，还能使用那台电脑上的文件和工具。\n\n现在可以先看看：\n\n- **herdr**：回答编程助手的问题，或批准它要运行的命令。\n- **今天**：替你做完了什么，还有什么在等你。\n- **看板**：移动一张卡片，或让它开始执行。")
    }

    // MARK: Coding agents

    struct Agent {
        var pane: String
        var workspace: String
        var agent: String
        var status: String
        var tab: String
        var title: String
        var minutes: Double
        var kind: String?
        var number: Int
        var tabId: String { "t" + pane.dropFirst() }
    }

    static let spaces: [(id: String, name: String)] = [("w1", "trailmap"), ("w2", "storefront"), ("w3", "website")]
    static func folder(_ workspace: String) -> String { "/Users/demo/" + (spaces.first { $0.id == workspace }?.name ?? "project") }

    static var agents: [Agent] {
        [
            Agent(pane: "p1", workspace: "w1", agent: "claude", status: "blocked", tab: t("Offline sync", "离线同步"),
                  title: t("Run the migration on staging", "在测试环境执行迁移"), minutes: 3, kind: "approve", number: 1),
            Agent(pane: "p3", workspace: "w1", agent: "codex", status: "working", tab: t("Map tiles", "地图瓦片"),
                  title: t("Cache map tiles for a whole trail", "缓存整条路线的地图瓦片"), minutes: 1, number: 2),
            Agent(pane: "p6", workspace: "w1", agent: "claude", status: "idle", tab: t("Release notes", "更新说明"),
                  title: t("Write the notes for 2.0", "撰写 2.0 的更新说明"), minutes: 190, number: 3),
            Agent(pane: "p2", workspace: "w2", agent: "claude", status: "blocked", tab: t("Checkout", "结账页"),
                  title: t("Choose the checkout layout", "选择结账页布局"), minutes: 8, kind: "ask", number: 1),
            Agent(pane: "p4", workspace: "w2", agent: "codex", status: "done", tab: t("Search", "搜索"),
                  title: t("Make product search forgive typos", "让商品搜索容忍拼写错误"), minutes: 21, number: 2),
            Agent(pane: "p5", workspace: "w3", agent: "claude", status: "working", tab: t("Landing page", "首页"),
                  title: t("Make the landing page load faster", "让首页加载更快"), minutes: 2, number: 1),
            Agent(pane: "p7", workspace: "w3", agent: "claude", status: "idle", tab: t("Dark mode", "深色模式"),
                  title: t("Fix the contrast in dark mode", "修正深色模式的对比度"), minutes: 420, number: 2),
        ]
    }

    static func snapshot(_ agents: [Agent]) -> JSONValue {
        [
            "version": "0.9.0",
            "workspaces": .array(spaces.map { w in
                ["workspace_id": .string(w.id), "label": .string(w.name), "tab_count": .number(Double(agents.count { $0.workspace == w.id }))]
            }),
            "tabs": .array(agents.map { a in
                ["tab_id": .string(a.tabId), "workspace_id": .string(a.workspace), "number": .number(Double(a.number)), "label": .string(a.tab), "agent_status": .string(a.status)]
            }),
            "panes": .array(agents.map { a in
                var p: [String: JSONValue] = [
                    "pane_id": .string(a.pane), "tab_id": .string(a.tabId), "workspace_id": .string(a.workspace), "agent": .string(a.agent),
                    "agent_status": .string(a.status), "cwd": .string(folder(a.workspace)), "turn_title": .string(a.title),
                    "agent_session": ["agent": .string(a.agent), "kind": "id", "value": .string("s-" + a.pane)],
                    "last_active": ms(ago(a.minutes)),
                ]
                if let k = a.kind { p["blocked_kind"] = .string(k) }
                return .object(p)
            }),
        ]
    }

    // An agent's transcript, one item at a time.

    static func said(_ id: String, _ kind: String, _ text: String, _ at: Date = .now) -> JSONValue {
        ["id": .string(id), "kind": .string(kind), "time": .string(iso(at)), "text": .string(text)]
    }

    static func tool(_ id: String, _ name: String, _ input: JSONValue, result: String?, _ at: Date = .now) -> JSONValue {
        var call: [String: JSONValue] = ["id": .string("call-" + id), "name": .string(name), "done": .bool(result != nil), "input": input]
        if let result { call["result"] = .string(result) }
        // The row's few words, as the server puts them (transcript.ts, toolSummary).
        if let line = input["description"] ?? input["command"] ?? input["file_path"] ?? input["questions"]?.array?.first?["question"] { call["summary"] = line }
        return ["id": .string(id), "kind": "tool", "time": .string(iso(at)), "tool": .object(call)]
    }

    static let migration = "npm run migrate -- --env staging"

    static var question: (text: String, header: String, options: [(String, String)]) {
        (t("Which checkout layout should I keep?", "结账页保留哪种布局？"), t("Layout", "布局"), [
            (t("One page", "单页"), t("Everything on one screen, with the total always in view", "全部内容在一页里，总价始终可见")),
            (t("Three steps", "分三步"), t("Address, delivery, then payment", "依次填写地址、配送和付款")),
        ])
    }

    static func transcript(_ pane: String) -> [JSONValue] {
        func a(_ m: Double) -> Date { ago(m) }
        switch pane {
        case "p1":
            return [
                said("p1-1", "user", t("Notes written without signal should reach the server later. Add what the sync needs.", "没有信号时写的笔记，之后要能传到服务器。把同步需要的部分加上。"), a(16)),
                tool("p1-2", "Read", ["file_path": "/Users/demo/trailmap/server/sync.ts"], result: "1\texport async function sync(user: string, edits: Edit[]) {\n2\t  // …\n3\t}", a(15)),
                tool("p1-3", "Edit", ["file_path": "/Users/demo/trailmap/server/sync.ts",
                                      "old_string": "export async function sync(user: string, edits: Edit[]) {",
                                      "new_string": "/** Edits arrive oldest first; one already here is skipped. */\nexport async function sync(user: string, edits: Edit[]) {\n  const seen = await db.editIds(user)\n  edits = edits.filter((e) => !seen.has(e.id))"],
                     result: "Updated server/sync.ts", a(12)),
                tool("p1-4", "Bash", ["command": "npm test -- sync", "description": s("Run the sync tests", "运行同步测试")], result: "✓ 14 tests passed", a(8)),
                said("p1-5", "assistant", t("Sync now works for notes written without signal:\n\n- Edits arrive oldest first.\n- One the server already has is skipped.\n- All 14 sync tests pass.\n\nThe new `edits` table needs a migration. I'd like to run it on **staging** first. Production stays as it is.",
                                            "没有信号时写的笔记，现在可以同步了：\n\n- 修改按时间从早到晚上传。\n- 服务器已经有的会跳过。\n- 14 个同步测试全部通过。\n\n新的 `edits` 表需要做一次迁移。我想先在**测试环境**执行，正式环境保持不变。"), a(4)),
                tool("p1-6", "Bash", ["command": .string(migration), "description": s("Create the edits table on staging", "在测试环境创建 edits 表")], result: nil, a(3)),
            ]
        case "p2":
            let q = question
            return [
                said("p2-1", "user", t("Checkout has two layouts behind a flag. Clean it up and keep one.", "结账页有两种布局，用开关控制。整理一下，只保留一种。"), a(14)),
                tool("p2-2", "Read", ["file_path": "/Users/demo/storefront/app/checkout/page.tsx"], result: "1\texport default function Checkout() {\n2\t  return flags.steps ? <Steps /> : <OnePage />\n3\t}", a(12)),
                said("p2-3", "assistant", t("Both layouts work and share the same form. The one-page layout is 180 lines shorter. The choice is yours, so I stopped before deleting either.",
                                            "两种布局都能用，表单也是共用的。单页布局的代码少 180 行。这个选择应该由你来定，所以我还没有删除任何一种。"), a(9)),
                tool("p2-4", "AskUserQuestion", ["questions": [["question": .string(q.text), "header": .string(q.header), "multiSelect": false,
                                                                "options": .array(q.options.map { ["label": .string($0.0), "description": .string($0.1)] })]]], result: nil, a(8)),
            ]
        case "p3":
            return [
                said("p3-1", "user", t("Let people download the map for a whole trail before they leave.", "让用户出发前就能下载整条路线的地图。"), a(9)),
                said("p3-2", "assistant", t("I'll work out which tiles a trail crosses, then fetch them in the background with a size shown first.", "我先算出一条路线经过哪些瓦片，再在后台下载，并提前显示大小。"), a(7)),
                tool("p3-3", "Edit", ["file_path": "/Users/demo/trailmap/ios/TileCache.swift", "old_string": "func tiles(in rect: MapRect) -> [Tile]",
                                      "new_string": "/// Every tile within 500 m of the trail, zoom 10 to 15.\nfunc tiles(along trail: Trail) -> [Tile]"], result: "Updated ios/TileCache.swift", a(4)),
                tool("p3-4", "Bash", ["command": "swift test --filter TileCache", "description": s("Run the tile cache tests", "运行瓦片缓存测试")], result: nil, a(1)),
            ]
        case "p4":
            return [
                said("p4-1", "user", t("Searching \"sneekers\" finds nothing. Make product search forgive typos.", "搜索“sneekers”什么都找不到。让商品搜索能容忍拼写错误。"), a(48)),
                tool("p4-2", "Edit", ["file_path": "/Users/demo/storefront/lib/search.ts", "old_string": "where: { name: { contains: q } }",
                                      "new_string": "where: { name: { similarTo: q, atLeast: 0.35 } }"], result: "Updated lib/search.ts", a(36)),
                tool("p4-3", "Bash", ["command": "npm test -- search", "description": s("Run the search tests", "运行搜索测试")], result: "✓ 22 tests passed", a(25)),
                said("p4-4", "assistant", t("Search now finds products with up to two wrong letters.\n\n- \"sneekers\" → **Sneakers**, 24 products\n- \"jaket\" → **Jacket**, 11 products\n\nExact matches still come first. A search takes 9 ms, up from 6 ms.",
                                            "现在最多错两个字母也能搜到商品。\n\n- “sneekers” → **Sneakers**，24 件商品\n- “jaket” → **Jacket**，11 件商品\n\n完全匹配的结果仍然排在最前面。一次搜索耗时从 6 毫秒变为 9 毫秒。"), a(21)),
            ]
        case "p5":
            return [
                said("p5-1", "user", t("The landing page feels slow on a phone. Make it load faster.", "首页在手机上打开很慢，让它加载得更快。"), a(11)),
                tool("p5-2", "Bash", ["command": "npx lighthouse http://localhost:3000 --quiet", "description": s("Measure the page", "测量页面速度")], result: "Largest Contentful Paint  3.8 s\nTotal Blocking Time       420 ms", a(8)),
                said("p5-3", "assistant", t("The first picture is 2.4 MB, and that is most of the 3.8 seconds. I'm making smaller sizes of it now.", "第一张图片有 2.4 MB，3.8 秒里大部分时间都花在它上面。我正在生成更小的尺寸。"), a(5)),
                tool("p5-4", "Bash", ["command": "node scripts/images.mjs hero.jpg", "description": s("Make smaller pictures", "生成更小的图片")], result: nil, a(2)),
            ]
        case "p6":
            return [
                said("p6-1", "user", t("Write the release notes for 2.0, short and plain.", "写一份 2.0 的更新说明，简短直白。"), a(200)),
                said("p6-2", "assistant", t("**Trailmap 2.0**\n\n- Download a trail's map before you go.\n- Notes work without signal and sync later.\n- Share a hike with one link.", "**Trailmap 2.0**\n\n- 出发前可以下载路线地图。\n- 没有信号也能写笔记，之后自动同步。\n- 用一个链接分享一次徒步。"), a(190)),
            ]
        case "p7":
            return [
                said("p7-1", "user", t("The grey text is hard to read in dark mode.", "深色模式下的灰色文字看不清。"), a(440)),
                said("p7-2", "assistant", t("The captions were 2.9:1 against the background. They are now 5.1:1, and nothing changed in light mode.", "说明文字与背景的对比度原来是 2.9:1，现在是 5.1:1。浅色模式没有变化。"), a(420)),
            ]
        default: return []
        }
    }

    /// The prompt on an agent's screen, as its terminal draws it: the card
    /// over the composer is read from it.
    static func screen(_ a: Agent, picked: Int) -> String {
        func mark(_ i: Int) -> String { i == picked ? "❯" : " " }
        switch a.status == "blocked" ? a.kind : nil {
        case "approve":
            return """
            ╭──────────────────────────────────────────────────────────────────────╮
            │ Bash command                                                         │
            │                                                                      │
            │   \(migration)                                   │
            │   Create the edits table on staging                                  │
            │                                                                      │
            │ Do you want to proceed?                                              │
            │ \(mark(0)) 1. Yes                                                             │
            │ \(mark(1)) 2. No, and tell Claude what to do differently (esc)                │
            ╰──────────────────────────────────────────────────────────────────────╯
            """
        case "ask":
            let q = question
            return """
             ☐ \(q.header)

            \(q.text)

            \(mark(0)) 1. \(q.options[0].0)
                 \(q.options[0].1)
            \(mark(1)) 2. \(q.options[1].0)
                 \(q.options[1].1)
            \(mark(2)) 3. Type something.

            Enter to select · Tab/Arrow keys to navigate · Esc to cancel
            """
        default:
            return "\(a.title)\n\n> "
        }
    }

    static var agentReply: String {
        t("This is the demo, so no agent ran. With your computer paired, your message goes to the agent working there, and its steps and reply show up here.",
          "这是演示模式，没有编程助手在运行。和你的电脑配对后，消息会发给在那里工作的编程助手，它的步骤和回复会显示在这里。")
    }

    // MARK: Boards

    static let board = "demo-board"

    static var cards: [JSONValue] {
        func card(_ id: String, _ order: Int, _ column: String, _ title: String, _ body: String, pane: String? = nil, reply: String? = nil, needsYou: Bool = false) -> JSONValue {
            var o: [String: JSONValue] = ["id": .string(id), "boardId": .string(board), "order": .number(Double(order)), "column": .string(column),
                                          "title": .string(title), "body": .string(body), "needsYou": .bool(needsYou)]
            if let pane, let a = agents.first(where: { $0.pane == pane }) { o["chat"] = chat(a) }
            if let reply { o["lastReply"] = .string(reply) }
            return .object(o)
        }
        return [
            card("c1", 0, "todo", t("Share a hike with one link", "用一个链接分享徒步路线"), t("Anyone with the link sees the route and photos. No sign-in.", "拿到链接的人都能看到路线和照片，不需要登录。")),
            card("c2", 1, "todo", t("Show sunset time on the trail page", "在路线页显示日落时间"), t("Warn when a hike would end after dark.", "如果走完时天已经黑了，要提醒。")),
            card("c3", 2, "todo", t("Larger text in the elevation chart", "放大海拔图里的文字"), ""),
            card("c4", 0, "doing", t("Notes that work without signal", "没有信号也能写笔记"), t("Save on the phone first, send later.", "先存在手机上，之后再发送。"), pane: "p1", needsYou: true),
            card("c5", 1, "doing", t("Download a whole trail's map", "下载整条路线的地图"), t("Say how big it is before it starts.", "开始之前先显示大小。"), pane: "p3"),
            card("c6", 0, "review", t("Release notes for 2.0", "2.0 的更新说明"), "", pane: "p6", reply: t("Three points, plain words. Ready to read.", "一共三点，文字直白，可以看了。")),
            card("c9", 1, "review", t("Share the elevation chart as a picture", "把海拔图存成图片分享"), "", reply: t("Added to the share menu. It keeps the trail's name and length on the picture.", "已加到分享菜单，图片上保留路线名和长度。")),
            card("c10", 2, "review", t("Keep the screen on while hiking", "徒步时保持屏幕常亮"), "", reply: t("It is a switch in Settings, off by default. It turns itself off when the battery is under 20%.", "在设置里加了开关，默认关闭。电量低于 20% 时会自动停用。")),
            card("c7", 0, "done", t("Fix the crash when a photo has no location", "修复照片没有位置信息时的崩溃"), "", reply: t("Fixed, with a test for it.", "已修复，并加了测试。")),
            card("c8", 1, "done", t("Faster start on older phones", "加快旧手机上的启动速度"), "", reply: t("Opens in 0.9 s, was 2.1 s.", "启动时间从 2.1 秒降到 0.9 秒。")),
        ]
    }

    static func chat(_ a: Agent) -> JSONValue {
        ["paneId": .string(a.pane), "workspaceId": .string(a.workspace), "workspace": .string(spaces.first { $0.id == a.workspace }?.name ?? ""),
         "agent": .string(a.agent), "status": .string(a.status), "title": .string(a.title)]
    }

    static func board(_ cards: [JSONValue]) -> JSONValue {
        func n(_ c: String) -> JSONValue { .number(Double(cards.count { $0["column"]?.string == c })) }
        return ["id": .string(board), "name": "Trailmap 2.0", "workspace": "trailmap", "parallel": 2, "follow": false,
                "counts": ["todo": n("todo"), "doing": n("doing"), "review": n("review"), "done": n("done"),
                           "needsYou": .number(Double(cards.count { $0["needsYou"]?.bool == true }))]]
    }

    // MARK: Today, routines, memories

    /// `approved`: the hotel's been answered.
    static func today(approved: Bool?, agents: [Agent]) -> JSONValue {
        func row(_ id: String, _ kind: String, _ title: String, _ status: String, _ summary: String, _ minutes: Double, pane: String? = nil) -> JSONValue {
            var o: [String: JSONValue] = ["id": .string(id), "kind": .string(kind), "title": .string(title), "status": .string(status), "summary": .string(summary), "at": .string(iso(ago(minutes)))]
            if let pane { o["herdrPaneId"] = .string(pane) } else { o["messageId"] = .string(mainThread + "-1") }
            return .object(o)
        }
        var attention: [JSONValue] = []
        if approved == nil {
            attention.append(row("approval:hotel", "approval", t("Book the Kyoto hotel", "预订京都的酒店"), "pending", t("Two nights, March 12 to 14, ¥48,200", "两晚，3 月 12 日至 14 日，48,200 日元"), 9))
        }
        for a in agents where a.status == "blocked" {
            attention.append(row("herdr:" + a.pane, "herdr", spaces.first { $0.id == a.workspace }?.name ?? "", "blocked", a.title, a.minutes, pane: a.pane))
        }
        var items = [
            row("search", "dispatch", t("Product search", "商品搜索"), "done", t("Search now finds products with up to two wrong letters. All tests pass.", "现在最多错两个字母也能搜到商品，测试全部通过。"), 21),
            row("brief", "routine", t("Morning brief", "早间简报"), "done", t("The design review moved to 11:00. The train to Kyoto leaves at 17:03.", "设计评审改到了 11:00，去京都的火车 17:03 发车。"), 95),
            row("mail", "inbound", t("Mail · Invoice", "邮件 · 发票"), "done", t("The studio's invoice is due Friday. It is saved in Documents.", "工作室的发票周五到期，已存到“文稿”。"), 160),
        ]
        if let approved {
            items.insert(row("hotel", "dispatch", t("Book the Kyoto hotel", "预订京都的酒店"), "done",
                             approved ? t("Approved in the demo. Nothing was booked.", "已在演示中批准，没有真的预订。") : t("Declined. Nothing was booked.", "已拒绝，没有预订。"), 0), at: 0)
        }
        return ["running": 1, "attention": .array(attention), "items": .array(items), "quiet": []]
    }

    static func personal(_ settings: JSONValue, approved: Bool?) -> JSONValue {
        ["threadId": .string(mainThread), "settings": settings, "today": ["spentUsd": .number(0.42), "budgetUsd": 5, "over": false],
         "running": 1, "pendingApprovals": .number(approved == nil ? 1 : 0), "notifications": ["status": "off", "platform": "darwin"]]
    }

    static let personalSettings: JSONValue = [
        "reportResults": true, "proactive": true, "newTopics": false, "dailyBudgetUsd": 5,
        "permissions": ["web": "allow", "browser": "ask", "files": "allow", "send": "ask", "spend": "ask"],
        "routing": ["email": true, "telegram": false, "notifications": false, "mutedApps": [], "autoHandle": false],
    ]

    static var routines: [JSONValue] {
        func job(_ id: String, _ name: String, _ schedule: String, _ prompt: String, _ result: String, _ minutes: Double) -> JSONValue {
            ["id": .string(id), "name": .string(name), "scheduleType": "cron", "schedule": .string(schedule), "enabled": true,
             "payload": ["agentTurn": .string(prompt)], "lastRunAt": .string(iso(ago(minutes))), "lastRunResult": .string(result), "runCount": 24]
        }
        return [
            job("brief", t("Morning brief", "早间简报"), "0 8 * * *", t("Tell me what changed overnight and what's on today.", "告诉我昨晚有什么变化，今天有什么安排。"), t("The design review moved to 11:00.", "设计评审改到了 11:00。"), 95),
            job("deps", t("Check for library updates", "检查依赖更新"), "0 9 * * 1", t("List library updates worth taking, and why.", "列出值得升级的依赖，并说明原因。"), t("Two updates are worth taking.", "有两个依赖值得升级。"), 2900),
        ]
    }

    static var memories: [JSONValue] {
        func item(_ id: String, _ text: String, _ days: Double) -> JSONValue {
            ["id": .string(id), "content": .string(text), "metadata": ["tags": [], "source": "chat", "accessCount": 3],
             "createdAt": .string(iso(ago(days * 1440))), "updatedAt": .string(iso(ago(days * 1440)))]
        }
        return [
            item("m1", t("Prefers short release notes in plain words.", "更新说明喜欢简短、直白。"), 2),
            item("m2", t("Travels light, and picks the train over flying when it is under five hours.", "出行喜欢轻装；五小时以内优先坐火车。"), 9),
            item("m3", t("Wants to be asked before anything touches production.", "任何涉及正式环境的操作都要先问。"), 20),
        ]
    }

    static func usage(period: String) -> JSONValue {
        let days = switch period { case "day": 1; case "week": 7; default: 30 }
        let f = DateFormatter()
        f.calendar = Calendar(identifier: .gregorian)
        f.locale = Locale(identifier: "en_US_POSIX")
        f.dateFormat = "yyyy-MM-dd"
        let tokens = (0..<days).map { i in Double(42_000 + (i * 37 % 11) * 6_500) }
        let all = tokens.reduce(0, +)
        let cost = all / 1_000_000 * 4
        return [
            "pricingReady": true,
            "summary": ["totalCost": .number(cost), "totalTokens": .number(all), "totalInputTokens": .number(all * 0.3), "totalOutputTokens": .number(all * 0.1),
                        "totalCachedTokens": .number(all * 0.55), "totalCacheWriteTokens": .number(all * 0.05), "messageCount": .number(Double(days * 14)), "unknownPricingModelCount": 0],
            "byProvider": [["providerId": "demo", "providerName": s("Demo", "演示"), "totalTokens": .number(all), "cost": .number(cost)]],
            "byModel": [["providerId": "demo", "providerName": s("Demo", "演示"), "modelId": "alma-demo", "totalTokens": .number(all), "cost": .number(cost)]],
            "byDate": .array(tokens.enumerated().map { i, n in
                ["date": .string(f.string(from: .now.addingTimeInterval(Double(i - days + 1) * 86_400))), "totalTokens": .number(n), "cost": .number(n / 1_000_000 * 4)]
            }),
        ]
    }

    static var quotas: JSONValue {
        func window(_ name: String, _ used: Double, hours: Double) -> JSONValue {
            ["name": .string(name), "used": .number(used), "resetsAt": .string(iso(.now.addingTimeInterval(hours * 3600)))]
        }
        return ["pending": false, "accounts": [
            ["id": "claude", "provider": "claude", "name": "Claude", "label": s("Demo account", "演示账号"), "windows": [window("5 hours", 36, hours: 2.4), window("7 days", 58, hours: 71)]],
            ["id": "codex", "provider": "codex", "name": "Codex", "label": s("Demo account", "演示账号"), "windows": [window("5 hours", 12, hours: 3.7), window("Weekly", 41, hours: 98)]],
        ]]
    }
}
