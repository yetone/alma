# Postmortem: 收件箱卡片内容与设备列表修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-843 |
| **严重级别** | P1 - 高（收件箱核心显示与角标计数错误，影响用户对未决事项的判断） |
| **影响范围** | 所有打开收件箱聊天卡片的客户端；使用 `alma thread wait` 和 leads 读取回复的内部调用；配对多台 Alma 计算机的 iOS 手机用户 |
| **发生时间** | 2027-01-01 ~ 2027-01-01 |
| **持续时间** | 约 39 分钟（两次修复提交间隔；实际用户影响时间未记录） |
| **修复 Commits** | 2 个 |

## 事故描述

在收件箱中，打开某张聊天卡片时，用户最后一条消息下方显示的机器人回复不是真实回复，而是压缩提示：

> 🗜️ Context Compacted, … earlier messages were summarized

而列表行里的预览内容却是正确的。根因在于卡片详情接口读取聊天记录时，只读取 `message`，不读取 `metadata`，且只取纯文本 part，忽略了模型通过 `AttemptCompletion` 写入的回答。压缩提示在存储中是一行带文本的 assistant 消息，只有 `metadata.isCompactionIndicator` 才能区分它；静默回复、被标记的重复回复、Alma 以用户名义注入给模型的恢复提示等同样被错误当成真实内容。真实回复因为模型以 `AttemptCompletion` 结束而没有文本 part，被跳过。同类问题也出现在 `alma thread wait`、leads、收件箱 adopt 查询、推送通知的 “replied” 判断和运行状态中。

另一个问题出现在 iPhone 客户端。一个聊天可能同时存在于两台已经配对的电脑上。手机的收件箱角标按电脑逐个累加 `count`，导致同一会话被重复计数。例如一台电脑有 2 个待决会话实际在另一台已配对电脑上，手机如果同时配对两台，角标会把 2 误计成 4。根因是 silent push 中没有携带“哪些会话属于哪台其他电脑”的 `far` 信息，手机只能盲目求和。修复后，服务器在推送中附带 `far`，手机端根据已配对电脑的 `core` 进行去重，保证一个聊天只计一次。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2027-01-01 05:48 | 修复手机角标重复计数：推送增加 `far` 字段，iOS 端解析并按 `core` 去重 | `307a4b79c` |
| 2027-01-01 06:27 | 修复收件箱打开卡片把压缩提示当回复：跳过隐藏行并读取 `AttemptCompletion` | `baf53faf4` |

## 根因分析

### 核心问题 1：收件箱回复读取没有建模“哪些行不是人说的”

#### 问题 1.1：`AlmaMessages` 只提取文本 part，无法读取 `AttemptCompletion`

**文件**: `electron/server.ts`

**问题**：leads 的 `AlmaMessages` 中有一个局部函数 `textOf`，它只过滤 `type === 'text'` 的 parts。对于 Gemini 类模型，回答可能写在 `tool-AttemptCompletion` 的 `input.result` 或 `output.result` 中，文本 part 可能为空。因此真实回复被当作空回复而跳过。

```typescript
// 问题代码
const textOf = (parts: unknown): string =>
    (Array.isArray(parts) ? parts : [])
        .filter((p): p is { type: string; text: string } =>
            !!p && (p as { type?: unknown }).type === 'text' &&
            typeof (p as { text?: unknown }).text === 'string')
        .map(p => p.text)
        .join('\n')
        .trim();
```

后面的循环也只做：

```typescript
const text = textOf(row.message?.parts);
if (text) out.push({ role, text });
```

**修复**：不再手工遍历 `parts`，改为调用 `lastSaidOnPath`。该函数内部使用 `getAssistantResponseText`，能够同时读取普通文本 part 与 `AttemptCompletion` 的结果。

```typescript
// 修复代码
return lastSaidOnPath(
    activePath,
    id => databaseService.getMessageById(id) as any,
    limit,
);
```

#### 问题 1.2：只看 `role`，没有排除 `hiddenInChat` 行

**文件**: `electron/server.ts`, `electron/threadFanout.ts`

**问题**：旧逻辑只过滤 `role !== 'user' && role !== 'assistant'`，以及 `parentToolCallId`。但压缩提示本身就是一行普通 assistant 消息，只靠 `metadata.isCompactionIndicator` 才能识别。静默回复、摘要行、重复回复、恢复注入等也属于“在聊天中被隐藏”的行。

```typescript
// 问题代码：只看角色，不看 metadata
if (!row || row.parentToolCallId) continue;
const role = row.message?.role;
if (role !== 'user' && role !== 'assistant') continue;
const text = textOf(row.message?.parts);
if (text) out.push({ role, text });
```

**修复**：新增 `hiddenInChat` 判定，并在 `lastSaidOnPath` 中跳过这些行。

```typescript
// 修复代码：统一判定“聊天中隐藏的行”
function hiddenInChat(row: ReplyRow): boolean {
    const { message, metadata } = row;
    return (
        isCompactionRow(row) ||
        isSilentReply(message, metadata) ||
        isHiddenDuplicateReply(message, metadata) ||
        isRecoveryInjected(message, metadata) ||
        (message?.role === 'user' && !!metadata?.personalNudge)
    );
}
```

`lastSaidOnPath` 在遍历 active path 时会跳过 `hiddenInChat(row)`，因此压缩提示、静默回复、重复回复等不会再被当作最后回复。

#### 问题 1.3：`lastReplyOnPath` 未跳过 compaction 行

**文件**: `electron/threadFanout.ts`, `server-go/internal/server/runstatus.go`

**问题**：运行状态使用的 `lastReplyOnPath` 原本只跳过 `isOutsideNotice(row)`，没有跳过 compaction 行。它会认为压缩提示是最后一条 assistant 回复。

```typescript
// 问题代码
if (role !== 'assistant' || isOutsideNotice(row)) continue;
```

**修复**：增加 `isCompactionRow(row)` 判断。

```typescript
// 修复代码
if (role !== 'assistant' || isOutsideNotice(row) || isCompactionRow(row)) continue;
```

#### 问题 1.4：Go 端 adopt 查询、推送回复判断同样缺少对隐藏行的过滤

**文件**:
- `server-go/internal/server/inbox_routes.go`
- `server-go/internal/server/push.go`
- `server-go/internal/server/runstatus.go`
- `server-go/internal/server/g159_leadgo.go`

**问题**：Go 端多个读取“最后回复”的入口存在与 Node 端相同的问题：

- 收件箱 `adopt` 查询取最新的 assistant 行，无论该行是什么。
- 推送通知的 “replied” 判断会误把 compaction 行当成回复。
- 运行状态和 `alma thread wait` 也没有跳过 compaction 行。

**修复**：Go 端加入与 Node 端等价的 `hiddenInChat` / compaction 过滤逻辑，并读取 `AttemptCompletion` 结果。对应测试为：

- `TestInboxDetailHiddenRows`
- `TestInboxCompactionIsNoReply`
- `TestG159LeadHostReads`
- `TestRunStatusIdle`

### 核心问题 2：手机角标按电脑简单累加，缺少跨设备去重依据

#### 问题 2.1：iOS 收到推送后直接存储原始 `count`，没有去重信息

**文件**: `ios-native/Alma/App/AppModel.swift`

**问题**：推送只携带 `count`，手机只能按电脑保存计数。`inbox.counted` 和 `push` 处理都直接调用 `InboxCounts.set(n, for: computer)`，无法识别同一会话是否也被另一台电脑统计。

```swift
// 问题代码
inbox.counted = { [weak self] computer, n in
    InboxCounts.set(n, for: computer)
    self?.showBadge()
}

// 问题代码
InboxCounts.set(push.count, for: id)
```

**修复**：推送中新增 `far`；同时保存每台电脑自己的 `core`。

```swift
// 修复代码
inbox.counted = { [weak self] computer, n in
    InboxCounts.set(n, for: computer) // each chat once already
    InboxCounts.set(core: self?.inbox.feeds[computer]?.list?.core ?? "", for: computer)
    self?.showBadge()
}

// 修复代码
InboxCounts.set(push.count, far: push.far, for: id)
```

#### 问题 2.2：`InboxCounts.badge` 只做简单求和

**文件**: `ios-native/Alma/Inbox/InboxPush.swift`

**问题**：角标计算只是把每台电脑的 `count` 相加。如果一个聊天存在于两台已配对电脑上，它会被计两次。

```swift
// 问题代码
static func badge(of computers: [String], level: NotifyLevel, _ d: UserDefaults = .standard) -> Int {
    guard level != .off else { return 0 }
    let all = all(d)
    return computers.reduce(0) { $0 + (all[$1] ?? 0) }
}
```

**修复**：解析 `far`，保存 `core` 映射，并在角标计算时：

- 对每台电脑，先减去已知在“其他已配对电脑”上的会话数；
- 对不在当前配对列表中的其他电脑核心，取所有已配对电脑中报告数量的最大值，加回总角标。

```swift
// 修复代码
static func badge(of computers: [String], level: NotifyLevel, _ d: UserDefaults = .standard) -> Int {
    guard level != .off else { return 0 }
    let all = all(d)
    let far = d.dictionary(forKey: farKey) as? [String: [String: Int]] ?? [:]
    let cores = d.dictionary(forKey: coresKey) as? [String: String] ?? [:]
    let here = Set(computers.filter { all[$0] != nil }.compactMap { cores[$0] })
    var n = 0, strange: [String: Int] = [:]
    for c in computers {
        guard let has = all[c] else { continue }
        let of = far[c] ?? [:]
        n += max(0, has - of.values.reduce(0, +))
        // Of a computer that isn't paired, by whoever lists the most.
        for (core, k) in of where !here.contains(core) { strange[core] = max(strange[core] ?? 0, k) }
    }
    return n + strange.values.reduce(0, +)
}
```

同时新增 `far` 解析：

```swift
// 修复代码
far = Dictionary(
    (alma["far"] as? String ?? "")
        .split(separator: " ")
        .compactMap { s in
            guard let cut = s.lastIndex(of: ":"),
                  cut > s.startIndex,
                  let k = Int(s[s.index(after: cut)...]),
                  k > 0 else { return nil }
            return (String(s[..<cut]), k)
        },
    uniquingKeysWith: +,
)
```

#### 问题 2.3：服务端推送 payload 没有携带 `far`

**文件**:
- `server-go/internal/mobilepush/inbox.go`
- `server-go/internal/server/inbox.go`
- `server-go/internal/server/inbox_phones.go`

**问题**：服务端 `Sender.Inbox` 只发送 `kind`、`count`、`gone`，手机没有足够信息去重。`inboxPhones.changed` 也没有计算和比较 `far`，导致 `far` 变化时不会触发新推送。

```go
// 问题代码
func (s *Sender) Inbox(ctx context.Context, count int, gone []Gone) bool
```

**修复**：

`Sender.Inbox` 增加 `far` 参数，并写入推送 payload：

```go
// 修复代码
func (s *Sender) Inbox(ctx context.Context, count int, far string, gone []Gone) bool {
    // ...
    alma := jsonx.NewRecord(5)
    alma.Set("kind", "inbox")
    alma.Set("count", strconv.Itoa(count))
    if far != "" {
        alma.Set("far", far)
    }
    // ...
}
```

`inbox_phones.go` 新增 `inboxFar`，从当前收件箱 items 中统计哪些会话属于其他电脑：

```go
// 修复代码
func inboxFar(items []inbox.Item, core string) string {
    n := map[string]int{}
    for i := range items {
        it := &items[i]
        if it.Group != inbox.Decide || it.Later > 0 {
            continue
        }
        if c, _, ok := strings.Cut(it.Mesh, "|"); ok && c != "" && c != core {
            n[c]++
        }
    }
    out := make([]string, 0, len(n))
    for _, c := range slices.Sorted(maps.Keys(n)) {
        out = append(out, c+":"+strconv.Itoa(n[c]))
    }
    return strings.Join(out, " ")
}
```

`inboxPhones` 增加 `far`/`farSaid` 状态，并在变化时触发等待推送：

```go
// 修复代码
if p.left != p.knows || p.count != p.said || p.far != p.farSaid {
    p.waitLocked(inboxPhonesWait)
}
```

## 复现步骤

### 复现“Context Compacted 被当成回复”

1. 创建一个使用个人 bot 的聊天，发送一个复杂请求。
2. 等待模型以 `AttemptCompletion` 结束回答，并在后续触发一次压缩。
3. 在任意客户端打开收件箱，点开该聊天卡片。
4. 预期显示真实回复，实际显示 `Context Compacted`。
5. 在命令行运行 `alma thread wait`，可能也会把压缩提示当成最后回复。

### 复现“角标重复计数”

1. 配对两台 Alma 电脑和一个 iPhone。
2. 在一台电脑上创建会话，并使其出现在两台电脑的待决列表中。
3. 等待 silent push 更新角标。
4. 修复前：角标为两台电脑 `count` 之和；修复后：同一会话只计一次。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `baf53faf4` | fix(inbox): 打开卡片显示机器人真实回复，而不是 “Context Compacted” |
| `307a4b79c` | fix(inbox): 两台已配对电脑共有的一个聊天在手机角标上只算一个 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **收件箱卡片内容错误** | 高 | 用户打开卡片看到 `Context Compacted` 而不是真实回复，可能误以为机器人没有正常回答 |
| **自动化流程误判** | 高 | `alma thread wait`、leads 和运行状态误把压缩提示当回复，可能导致上层流程错误判断 |
| **角标计数错误** | 中/高 | iPhone 角标重复统计同一会话，用户对未决事项数量产生错误认知 |
| **推送/已回复判断不一致** | 中 | adopt 查询和 push notification 可能误判“已回复”，导致通知漏发或误发 |
| **收件箱内显示不一致** | 中 | 列表行预览正确，卡片详情错误，降低用户对产品可信度 |
| **测试覆盖缺失** | 低 | 多个读取最后回复的入口没有共享语义，导致同类问题在不同路径反复出现 |

## 经验教训

### 1. `role = 'assistant'` 不等于“助手说了这句话”

消息行可能是压缩提示、静默回复、重复标记或系统注入。任何读取“最后回复”的代码都必须同时检查 `metadata`，不能只按角色和文本 part 判断。

**行动项**: 在 Go 与 Node 双端统一维护 `hiddenInChat` / `lastSaidOnPath` 语义，禁止各处自行按 `role + text` 提取最后回复。

### 2. 一条回复不等于它的文本 parts

Gemini 类模型可能把最终答案写在 `AttemptCompletion` 中。所有需要回复文本的路径都应使用 `FinalReplyText` / `getAssistantResponseText` 等统一提取函数，而不是自己写 part 遍历。

**行动项**: 增加专门测试，覆盖“回复只写在 `AttemptCompletion`”和“compaction 行位于真实回复附近”的场景。

### 3. 展示同一数据的所有入口必须使用同一规则

收件箱列表行、卡片详情、adopt、push、运行状态、leads 应该共享同一个“最后回复”定义。本次事故中列表行是对的，卡片详情是错的，正是因为没有共享规则。

**行动项**: 将收件箱详情生成、列表预览、推送通知、运行状态统一到同一个回复提取模块，并建立跨 Go/Node 的一致性测试。

### 4. 跨设备计数不能只做简单累加

在多机配对场景下，计数接口必须携带归属信息。`far` 字段是去重的关键，客户端需要保存每台电脑的 `core` 并根据它去重。

**行动项**: 所有推送计数类 payload 都要求包含跨设备归属信息；客户端角标去重必须有单元测试覆盖多电脑配对场景。

## 预防措施

### 短期

- [ ] 为收件箱卡片、`alma thread wait`、leads、运行状态补充 compaction / silent / AttemptCompletion 场景的自动化测试
- [ ] 审查所有从 active path 读取最后回复的代码，统一替换为 `lastSaidOnPath` / `hiddenInChat`
- [ ] 增加 iOS 角标去重的单元测试覆盖多电脑配对场景
- [ ] 审查所有 push payload 是否携带手机端去重所需的 `far`

### 长期

- [ ] 在 Go 与 Node 之间建立共享的“消息可见性 / 最后回复”语义测试种子，防止双端实现漂移
- [ ] 将收件箱详情、列表预览、推送通知、运行状态统一到一个回复提取模块
- [ ] 为多设备配对场景建立 E2E 测试，覆盖同一会话在不同电脑上的计数与显示

## 相关文档

- `electron/server.ts` - Leads `AlmaMessages` 读取最后回复的 Node 端修复
- `electron/threadFanout.ts` - 新增 `lastSaidOnPath`、`hiddenInChat`，并修正 `lastReplyOnPath`
- `electron/threadFanout.test.ts` - Node 端隐藏行与 `AttemptCompletion` 测试
- `postmortem/842-the-inbox-quoted-a-compaction-as-the-reply.md` - 关联内部事故报告
- `server-go/internal/server/g159_leadgo.go` - Go 端 leads host 读取修复
- `server-go/internal/server/g159_leadgo_test.go` - 相应 Go 测试
- `server-go/internal/server/inbox_routes.go` - 收件箱详情 / adopt 查询修复
- `server-go/internal/server/inbox_test.go` - Go 收件箱测试
- `server-go/internal/server/push.go` - 推送通知回复判断修复
- `server-go/internal/server/runstatus.go` - 运行状态跳过 compaction 行
- `server-go/internal/server/runstatus_test.go` - 运行状态测试
- `ios-native/Alma/App/AppModel.swift` - iOS 收件箱计数与 `core` 映射
- `ios-native/Alma/Inbox/InboxPush.swift` - iOS 解析 `far` 与角标去重
- `ios-native/AlmaTests/InboxPushTests.swift` - iOS 角标去重测试
- `server-go/internal/mobilepush/inbox.go` - 推送 payload 增加 `far`
- `server-go/internal/mobilepush/inbox_test.go` - 推送测试
- `server-go/internal/server/inbox.go` - 将本机 `core` 传入 `phones.changed`
- `server-go/internal/server/inbox_phones.go` - 计算并推送 `far`
- `server-go/internal/server/inbox_phones_test.go` - 相应服务端测试