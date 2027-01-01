# Postmortem: 移动中继消息发送可靠性修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-269 |
| **严重级别** | P1 - 高（移动端会话不可达、发送消息丢失或无限等待） |
| **影响范围** | 通过 `relay.alma.now` 连接桌面端中继的 iOS 原生端；同一中继配对同时存在多台桌面端的会话；在锁屏、Wi-Fi 切换、隧道中断窗口内发送消息的用户 |
| **发生时间** | 2026-09-20 23:20 ~ 2026-09-21 05:41 (+0800) |
| **持续时间** | 用户受影响断续约 6 小时 21 分钟；其中稳定修复集中在 2026-09-21 03:31–05:41，约 2 小时 10 分钟 |
| **修复 Commits** | 3 个 |

## 事故描述

本次事故表现为三组相互关联的可靠性故障，核心都围绕「移动端通过中继隧道发送/读取消息」的链路：

1. **两台桌面端争抢同一配对**：中继服务对同一 `tokenHash` 只保留一个桌面 agent。旧的桌面端收到 `4000: Replaced by a newer connection` 后仍按普通掉线处理，1 秒后自动重连并把对方顶掉。两台桌面端因此每秒互相替换，手机端每次请求都可能落到不同的桌面数据库——线程列表来自 A 机，点开线程的 `GET /api/threads/:id` 打到 B 机，出现「列表在、消息没了」或整页 skeleton。

2. **iOS 中继隧道假活**：手机锁屏或 Wi-Fi 切换后，`RelayTunnel` 仍保持 `ready`。实际上底层 TCP 已死，随后经隧道发送的 HTTP 请求或 WebSocket `open` 没有任何超时，表现为无限 spinner。`ThreadModel.send` 在 `ensureCreated()` 成功后才插入乐观气泡，慢隧道下用户发出消息后看不到任何反馈。

3. **写成功不等于送达**：`generate_response` 帧在隧道死亡前约 60ms 写入时，`write` 不抛错，但帧实际上没有到达任何地方。手机端没有 ack 跟踪、没有 watchdog，只能永远停在气泡加 typing dots 的状态。失败路径还会删除乐观气泡，用户点 Retry 也无法真正重发。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-09-20 23:19–23:21 | 用户从手机端发送问候消息，随后报告 message card 无法渲染 | - |
| 2026-09-20 23:30 | 隐藏测试实例以复制 profile 启动，携带同一中继配对码，开始与用户桌面端相互顶替 | - |
| 2026-09-21 03:16 | Release 模拟器线程列表卡 skeleton；`/api/mobile-relay/status` 显示两台桌面端 `connectedAt` 持续抖动，定位到配对抢占 | - |
| 2026-09-21 03:31 | 修复桌面端被顶替后不再自动重连，新增 `replaced` 状态与 `POST /api/mobile-relay/reconnect` 接管接口 | `1131f3db` |
| 2026-09-21 04:58 | 修复 iOS 中继隧道假活：新增 20s 心跳、45s 请求头超时、乐观消息先行落地 | `3d5a9b01` |
| 2026-09-21 05:41 | 修复发送可靠性：未确认发送追踪、15s watchdog、resync 补发、ThreadSocket 有界等待、ChatView attach/release 正确绑定 | `8584ff9e` |

## 根因分析

### 问题 1：桌面端不区分「被同配对他端顶替」与「普通网络掉线」

**文件**: `electron/mobile-relay-client.ts`

**问题**：中继协议规定同一配对下「后注册者赢」，新桌面 agent 注册成功时，旧 agent 会被中继以 `4000: Replaced by a newer connection` 关闭。但旧 agent 把 4000 当作普通网络断线，进入 1 秒起步的指数退避重连，随后反向顶掉对方。两台桌面端形成无限互顶。由于不同桌面通常连接不同的 SQLite 数据库，手机端同一次会话的不同请求可能命中不同数据库，导致 404。

```typescript
// 问题代码
ws.on('close', (code, reason) => {
    if (this.ws !== ws) return;
    this.ws = null;
    this.onDisconnect(code === 1000 ? null : `Relay connection closed (${code}${reason?.length ? `: ${reason}` : ''})`);
});
```

**修复**：收到 4000 后进入新的 `replaced` 状态：拆除隧道、清空 `connectedAt`、写入固定错误信息，停止一切自动重连。只有用户点击「Use this Mac / 改用这台」调用 `reconnect()` 才会主动重新接管配对。

```typescript
// 修复代码
ws.on('close', (code, reason) => {
    if (this.ws !== ws) return;
    this.ws = null;
    if (code === RELAY_CLOSE_REPLACED) {
        this.onReplaced();
        return;
    }
    this.onDisconnect(code === 1000 ? null : `Relay connection closed (${code}${reason?.length ? `: ${reason}` : ''})`);
});

private onReplaced(): void {
    this.teardownTunnels();
    this.connectedAt = null;
    if (this.stopped) {
        this.setState('stopped');
        return;
    }
    this.lastError = REPLACED_MESSAGE;
    console.warn(`[MobileRelay] ${REPLACED_MESSAGE}; staying disconnected until reconnect()`);
    this.setState('replaced');
}
```

同时新增主动接管方法：

```typescript
reconnect(): void {
    if (this.reconnectTimer) {
        clearTimeout(this.reconnectTimer);
        this.reconnectTimer = null;
    }
    this.reconnectDelay = RECONNECT_MIN_MS;
    this.stopped = false;
    if (this.ws) {
        const ws = this.ws;
        this.ws = null;
        try {
            ws.close(1000, 'Reconnecting');
        } catch {
            /* ignore */
        }
    }
    this.teardownTunnels();
    this.connectedAt = null;
    this.connect();
}
```

### 问题 2：中继隧道没有存活性证明和超时，死连接仍呈现 `ready`

**文件**: `ios-native/Alma/Relay/RelayTunnel.swift`

**问题**：手机端没有任何机制证明中继 socket 仍存活。锁屏、Wi-Fi 与蜂窝切换、长时间挂起后，底层 TCP 路径可能已经死亡，但 `RelayTunnel` 的状态仍是 `ready`。之后经过隧道发送的 HTTP 请求或 WebSocket open 都会无限挂起。健康检查缺失的根因是：中继边缘并不会主动 ping 手机端，而 `URLSessionWebSocketTask` 的 `sendPing` completion 在死路径上可能永远不会触发，必须用轮询而不是直接等待。

```swift
// 问题代码：ready 后什么都不做
private func markReady() {
    guard case .connecting = state else { return }
    setState(.ready)
}
```

**修复**：隧道 ready 后启动 20s 间隔心跳，每 10s 轮询一次 pong；超时无响应则主动 `fail`。同时新增 `checkAlive()`，在 `AppModel.resume()` 恢复前台或网络切换时先探测再发送。

```swift
static let heartbeatInterval: Duration = .seconds(20)
static let pongTimeout: Duration = .seconds(10)
static let headTimeout: Duration = .seconds(45)

private func markReady() {
    guard case .connecting = state else { return }
    setState(.ready)
    startHeartbeat()
}

func checkAlive() async {
    guard case .ready = state, let task else { return }
    let myEpoch = epoch
    let alive = await Self.ping(task, timeout: .seconds(5))
    guard epoch == myEpoch else { return }
    if alive {
        Log.relay.info("tunnel alive after resume")
    } else {
        fail("Relay tunnel unresponsive after resume")
    }
}
```

`AppModel.resume()` 对 relay backend 先执行 `checkAlive()`，再清理 socket 和 bootstrap：

```swift
if let relay = backend as? RelayBackend {
    // A dead tunnel is torn down here, which finishes its sockets
    // so they redial; a live one carries its sockets unharmed.
    await relay.tunnel.checkAlive()
} else {
    await socket?.kick()
    await questionSocket?.kick()
}
await bootstrap()
```

### 问题 3：写入帧不抛错，发送消息没有被确认或重发

**文件**: `ios-native/Alma/Chat/ThreadModel.swift`

**问题**：`socket.generate()` 返回成功只代表帧写到了本机 WebSocket 栈，不代表中继对端已收到。复现中，帧在隧道死亡前约 60ms 写入，`write` 没有抛错，但对端没收到，手机端永远停在气泡加 typing dots。旧实现没有 ack 跟踪，也没有任何超时校验；写入失败时还会删除乐观气泡，用户点击 Retry 因为线程为空而无效。

```swift
// 问题代码：写出即认为成功，失败删除气泡
do {
    try await socket.generate(.init(threadId: threadId, model: model, text: text, files: files, optimisticId: optimisticId, replaceMessageId: replacing, reasoningEffort: effort))
    Log.chat.info("send: generate_response sent after \(Date().timeIntervalSince(t0))s")
} catch {
    Log.chat.error("send: generate_response failed after \(Date().timeIntervalSince(t0))s: \(error.localizedDescription)")
    if let optimisticId { messages.removeAll { $0.id == optimisticId } }
    isGenerating = false
    lastError = error.localizedDescription
}
```

**修复**：发送写入后不立即视为完成，而是将发送放入 `unacked`，等待 Mac 通过 `message_added` 回显同一 `optimisticId` 才确认。若 15s 内没有回显，主动 `fetch()` 验证；若 resync snapshot 证明消息未落地，则重新发送。所有失败路径都保留气泡，`Retry` 可以真正重发。

```swift
// 修复代码：写成功只是进入 unacked 等待回显
if let optimisticId {
    unacked[optimisticId] = PendingSend(optimisticId: optimisticId, text: text, files: files)
    watchAck(optimisticId)
}

private func watchAck(_ optimisticId: String) {
    ackWatches[optimisticId]?.cancel()
    ackWatches[optimisticId] = Task { [weak self] in
        try? await Task.sleep(for: .seconds(15))
        guard !Task.isCancelled, let self, self.unacked[optimisticId] != nil else { return }
        Log.chat.error("send \(optimisticId) unacknowledged after 15s; verifying")
        await self.fetch()
    }
}

private func settleUnacked(snapshot: [ChatMessage]) async {
    guard !unacked.isEmpty else { return }
    let landed = Set(snapshot.compactMap(\.metadata.optimisticId))
    let ids = Array(unacked.keys)
    for id in ids {
        guard let p = unacked[id] else { continue }
        if landed.contains(id) || !messages.contains(where: { $0.id == id && $0.isOptimistic }) {
            acknowledge(id)
            continue
        }
        Log.chat.error("send \(id) never reached the Mac; resending")
        unacked[id] = nil
        ackWatches.removeValue(forKey: id)?.cancel()
        messages.removeAll { $0.id == id }
        await send(text: p.text, files: p.files)
    }
}
```

`message_added` 中确认：

```swift
case "message_added":
    guard let m = ChatMessage(e.data) else { break }
    if let opt = m.metadata.optimisticId { acknowledge(opt) }
    ledger.markLiveWrite(m.id)
    ...
```

### 问题 4：乐观气泡在 `ensureCreated()` 之后才插入，慢隧道下消息像失踪

**文件**: `ios-native/Alma/Chat/ThreadModel.swift`

**问题**：旧发送路径在最开始就等待 `ensureCreated()` 成功，之后才创建乐观消息和调用 socket。对于新对话，如果线程创建请求经过一个慢或假活的隧道，用户已经看到 composer 清空，但消息气泡迟迟不出现，必须退出重进才能看到。

```swift
// 问题代码
func send(text: String, files: [(mediaType: String, dataURL: String, filename: String)]) async {
    guard await ensureCreated() else { return }
    guard let socket = app.socket else { lastError = "Not connected"; return }
    ...
}
```

**修复**：拆分为两段。先立即插入乐观气泡并清空 composer，然后再等待 `ensureCreated()`；如果线程创建失败，保留该气泡并写入 `pendingDraftSend`，`Retry` 会重新发送。

```swift
let t0 = Date()
let replacing = editing?.id
editing = nil
// The bubble lands the moment the reader sends, before the server
// row exists or the frame is on the wire.
...
isGenerating = true
lastError = nil
sendTick &+= 1
guard await ensureCreated() else {
    Log.chat.error("send: thread creation failed after \(Date().timeIntervalSince(t0))s: \(self.lastError ?? "", privacy: .public)")
    // The row stays so Retry can resend it.
    pendingDraftSend = optimisticId.map { PendingSend(optimisticId: $0, text: text, files: files) }
    isGenerating = false
    return
}
```

### 问题 5：ChatView 释放线程模型使用 ID 而不是实例身份，存在误释放风险

**文件**: `ios-native/Alma/App/AppModel.swift`, `ios-native/Alma/Chat/ChatView.swift`

**问题**：`releaseThreadModel(_ id:)` 通过 ID 释放模型。若同一线程被新模型替换，或一个 presentation change 触发 onDisappear，就可能把另一个正在使用的模型从 registry 中删除，导致 live page 的事件路由失效。旧判断只看 `isGenerating`，没有考虑未确认发送等 pending work。

```swift
// 问题代码
func releaseThreadModel(_ id: String) {
    guard let m = threadModels[id], !m.isGenerating else { return }
    threadModels[id] = nil
    if let draft = m.draftId { threadModels[draft] = nil }
}
```

**修复**：只有当前实例持有该 slot 时才允许释放；有 pending work 时拒绝释放。ChatView 在 `onAppear` 重新 attach，`onDisappear` 用实例释放。

```swift
func attach(_ m: ThreadModel) {
    threadModels[m.threadId] = m
    if let draft = m.draftId { threadModels[draft] = m }
}

func releaseThreadModel(_ m: ThreadModel) {
    guard threadModels[m.threadId] === m, !m.hasPendingWork else { return }
    threadModels[m.threadId] = nil
    if let draft = m.draftId, threadModels[draft] === m { threadModels[draft] = nil }
}

var hasPendingWork: Bool { isGenerating || !unacked.isEmpty || pendingSend != nil }
```

```swift
.onAppear {
    Log.chat.info("chat view appear \(model.threadId)")
    app.attach(model)
}
.onDisappear {
    Log.chat.info("chat view disappear \(model.threadId)")
    app.releaseThreadModel(model)
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `1131f3db` | fix(relay): a desktop replaced by another on the same pairing stops reconnecting — 桌面端被顶替后停止自动重连，新增 `replaced` 状态与主动 `reconnect()` 接管接口 |
| `3d5a9b01` | fix(ios-native): keep the relay tunnel honest and land sent messages instantly — iOS 中继隧道新增心跳、存活探测与 45s 请求超时；乐观气泡在等待线程创建前落地 |
| `8584ff9e` | fix(ios-native): a send is pending until the Mac echoes it, never lost in a tunnel gap — 发送帧写入后追踪 ack，15s watchdog 验证，resync 补发；ThreadSocket 有界等待重连；ChatView attach/release 身份化 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **会话不可达** | 严重 | 同一配对有多台桌面端时，手机端线程列表来自一台桌面，点开后请求命中另一台桌面，出现 404 或无限 skeleton |
| **消息发送丢失** | 严重 | 帧在隧道死亡前写入不抛错，发送看起来成功但 Mac 从未收到，用户停留在气泡加 typing dots |
| **消息反馈延迟** | 高 | 新对话中发送消息时，乐观气泡需等待线程创建完成才出现，慢隧道下用户误以为消息未发出 |
| **诊断困难** | 高 | 旧实现没有 OSLog 或应用内日志，野外设备无法通过 Console 读取连接状态，排查缺乏依据 |
| **界面错误状态** | 中 | 隧道实际已死仍显示 `ready`，用户无法感知连接已失效，可能继续发送 |
| **重试失效** | 中 | 发送失败后气泡被删除，聊天页为空，`Retry` 无法实际重发消息 |

## 经验教训

### 1. 协议中「后来者赢」的语义必须在所有客户端同等落地

中继只负责用 `4000` 关闭旧连接，却不会告诉旧客户端「不要回来」。如果客户端不遵守这个关闭语义，服务端仲裁等于无效。所有涉及长连接、lease、主备竞争的协议，都必须显式区分「被替代」和「网络掉线」，并停止自动重连。

**行动项**: 将中继关闭码纳入正式协议 contract，建立桌面端、iOS 端、服务端的 `MobileRelayState` 状态机测试。

### 2. Socket 存在不等于连接活着

存在 WebSocket 对象、状态为 `ready`，都不代表路径真的能通。移动端必须先证明隧道活着，再放行任何请求。对于可能死亡的路径，必须使用应用层心跳、轮询 pong 和请求超时，而不是等待底层框架给出错误。

**行动项**: 对 `RelayTunnel` 和 `ThreadSocket` 添加网络切换、锁屏/解锁、静默杀死 socket 的集成测试，验证心跳和 `checkAlive()` 能主动失败并触发重拨。

### 3. 写入成功只是「本地被接受」，不是「对端已处理」

对于重要帧，尤其是用户主动发送的消息，必须建立 ack 或 echo 追踪。写成功后要等待业务回显；在回显缺失时主动验证或重发。用户输入属于不可丢失数据，任何失败路径都不能删除用户可见的乐观记录。

**行动项**: 建立统一发送确认模型：`optimisticId` 写入、`message_added` 确认、snapshot 查漏、watchdog 触发验证和自动重发。

### 4. UI 生命周期释放应基于对象身份，而不是业务 ID

当多个模型可能映射到同一线程 ID 时，ID-based release 会把新模型误认为旧模型并释放。UI 页面必须在 `onAppear` 显式 attach，在 `onDisappear` 用实例释放；只有仍持有 slot 的实例才能释放，且 pending work 未完成时不得释放。

**行动项**: 为 `AppModel.threadModels` 增加引用计数或 `hasPendingWork` 保护，并添加 presentation change 下的注册表一致性测试。

## 预防措施

### 短期

- [ ] 添加桌面端 `4000 replaced` 不重连、`reconnect()` 接管、普通掉线仍重连的单元测试
- [ ] 添加 iOS 隧道假活测试：锁屏、Wi-Fi 切换、静默丢弃 socket，验证心跳和 `checkAlive()` 能检测并重拨
- [ ] 添加发送 ack 丢失测试：写入后不推 `message_added`，验证 15s watchdog 和 resync 补发
- [ ] 在设置页和状态 API 中展示 `replaced` 状态及原因
- [ ] 审计隐藏测试实例启动流程，确保不会复制真实的中继配对码

### 长期

- [ ] 定义中继协议关闭码、状态机和客户端行为的正式规范，并同步到 Node、Cloudflare、桌面端、iOS 端
- [ ] 构建统一的移动发送 outbox，支持幂等键、服务端 echo、离线重试和持久化
- [ ] 增加 E2E 场景：两台桌面端同一配对、手机锁屏/解锁、网络切换、发送时隧道死亡
- [ ] 将连接日志和未确认发送指标纳入遥测，便于在真实设备上定位连接状态问题
- [ ] 将 `RelayTunnel` 的存活检测推广到桌面端与中继之间的连接，避免再次出现「看起来在线、实际不可用」

## 相关文档

- `electron/mobile-relay-client.ts` - 桌面端中继客户端，新增 `replaced` 状态与 `reconnect()` 主动接管
- `electron/server.ts` - `POST /api/mobile-relay/reconnect` HTTP 接口
- `electron/team/api.ts` - `TeamRelayStatus.state` 扩展 `replaced`
- `electron/mobile-relay-client.test.ts` - 被顶替不重连、主动接管、普通掉线重连、停止状态单元测试
- `postmortem/266-mobile-relay-pairing-takeover-war.md` - 前置事故 PM-266，配对抢占问题记录
- `src/components/settings/MobileRelaySettings.tsx` - 设置页 Taken over 状态与 Use this Mac 按钮
- `src/locales/en.json`, `src/locales/ja.json`, `src/locales/zh.json` - 中继设置 UI 三语文案
- `src/services/teamApiClient.ts` - 前端 Team Relay 状态类型
- `ios-native/Alma/Relay/RelayTunnel.swift` - iOS 中继隧道心跳、`checkAlive()`、45s 超时与日志
- `ios-native/Alma/Networking/ThreadSocket.swift` - iOS 线程 WebSocket 拨号、日志、有界重连等待
- `ios-native/Alma/Chat/ThreadModel.swift` - 乐观消息、`PendingSend`、`unacked`、`watchAck`、`settleUnacked`
- `ios-native/Alma/App/AppModel.swift` - resume 隧道探测、`attach/release` 生命周期优化
- `ios-native/Alma/Chat/ChatView.swift` - ChatView `onAppear`/`onDisappear` 的模型绑定
- `ios-native/Alma/Settings/ConnectionLogView.swift`, `ios-native/Alma/Settings/SettingsView.swift` - 应用内连接日志查看
- `ios-native/Alma/Support/Log.swift` - OSLog 与 in-app ring buffer 日志支持