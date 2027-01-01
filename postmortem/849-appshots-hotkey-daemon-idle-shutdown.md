# Postmortem: Appshots 快捷键在守护进程空闲退出后静默失效

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-849 |
| **严重级别** | P1 - 高严重（核心功能在使用一段时间后静默不可用） |
| **影响范围** | 所有在 macOS 上配置了 Appshots 热键、但在 ~15 分钟内未触发其它 computer-use 操作的用户 |
| **发生时间** | 2026-05-26 |
| **症状** | "Alma AppShots 快捷键老是按下去没用啊"——应用刚启动/刚配置完时热键正常，过一会儿就再也不触发了，重启 App 或重新切换设置才恢复 |
| **修复 Commits** | 1 个 |

## 事故描述

Appshots 的双修饰键监听（`⌘⌘` / `⌥⌥` / `⇧⇧`）由 Swift 守护进程 `AlmaComputerUse` 内的 `BareModifierMonitor`（一个 `CGEventTap`）实现。守护进程由 Electron 主进程以 `--idle-seconds 900` 拉起，**空闲 15 分钟后自动退出**以释放资源。

问题在于：**已 arm 的 CGEventTap 是一个纯被动监听器，它只向外广播 `appshot.monitor` 事件，从不向守护进程发送入站 RPC**。而守护进程判定"空闲"的唯一依据是 `lastActivity`，该字段**仅在 `processLine`（收到入站 RPC）时更新**。因此，只要用户配置好热键后不再主动使用其它 computer-use 功能，15 分钟后守护进程就会判定自己空闲并 `exit(0)`，连同进程内的 `CGEventTap` 一起消亡。

更糟的是，Electron 侧没有任何重新 arm 的机制：`appshotService` 只在**应用启动 restore** 和**用户在设置页切换热键**这两个时机调用 `appshotMonitorStart`。守护进程的 socket `close` 处理器（`computerUseManager`）只 reject 了挂起的 RPC，既不通知 `appshotService`，也不重新拉起守护进程。由于 Appshots 是被动监听者、永远不会主动发 RPC，守护进程死亡后**不会有任何东西把它重新拉起并重新 arm**。

最终表现就是用户反馈的："刚开始能用，过一会儿快捷键就按下去没反应了，重启才好。" 这是一个由**临时性守护进程模型**与**持久性后台功能**之间的设计张力导致的故障——与 PM-133/PM-134（线程模型、初次 arm 反馈、路由白屏）是**不同的根因**。

## 时间线

| 时间 | 事件 |
|------|------|
| 配置后 T+0 | 用户在设置页 arm 热键，`appshotMonitorStart` 成功，CGEventTap 正常工作 |
| T+15min（无其它 computer-use 活动） | 守护进程 idle timer 判定 `now - lastActivity > 900s`，调用 `shutdown()` → `exit(0)`，CGEventTap 随进程消亡 |
| T+15min 之后 | 用户按下热键 → 守护进程已不存在 → 无事件 → "按下去没用"。无任何机制重新拉起/重新 arm |
| 恢复 | 仅当用户重启 App（触发 restore）或在设置页重新切换热键（触发 `appshotMonitorStart`）时恢复 |

## 根因分析

### 根因 1（主因）: 守护进程在监听器已 arm 时仍会因空闲而退出

**文件**: `computer-use/src/Daemon.swift`

**问题**:
idle timer 只看 `lastActivity`，对"是否有 arm 的 Appshots 监听器"一无所知。而 CGEventTap 只向外推事件、从不更新 `lastActivity`，所以一个**活跃使用中**的热键监听器在守护进程眼里等同于"完全空闲"。

```swift
// 问题代码
t.setEventHandler { [weak self] in
    guard let self = self else { return }
    if Date().timeIntervalSince(self.lastActivity) > self.idleTimeoutSec {
        self.log("idle timeout reached; exiting")
        self.shutdown()
    }
}
```

**修复**:
arm 着的 Appshots 监听器本质上是一个**持久后台服务**，承载它的守护进程也必须持久。在 idle 判定中加一道前置守卫：只要 `BareModifierMonitor.shared.currentHotkeyName() != nil`，就把守护进程视为活跃（刷新 `lastActivity` 并跳过退出）。热键被解除（`appshot_monitor_stop`）后，`currentHotkey` 归 nil，守护进程恢复正常空闲退出行为。

```swift
// 修复代码
t.setEventHandler { [weak self] in
    guard let self = self else { return }
    // 已 arm 的 Appshots 热键是持久后台服务：监听双修饰键的 CGEventTap 就活在
    // 本进程里，且它只向外推事件、从不发入站 RPC，因此无法刷新 lastActivity。
    // 没有这道守卫，守护进程会在最后一次 RPC 后 ~15min 空闲退出，连同热键一起
    // 静默消亡——正是 "快捷键老是按下去没用" 的症状。监听器 arm 期间视为活跃。
    if BareModifierMonitor.shared.currentHotkeyName() != nil {
        self.lastActivity = Date()
        return
    }
    if Date().timeIntervalSince(self.lastActivity) > self.idleTimeoutSec {
        self.log("idle timeout reached; exiting")
        self.shutdown()
    }
}
```

### 根因 2（韧性）: 守护进程异常死亡后，Electron 侧不会重新 arm

**文件**: `electron/tools/computerUseManager.ts`, `electron/services/appshotService.ts`

**问题**:
即便修掉根因 1，守护进程仍可能因**崩溃 / 被 kill / 系统异常**而非空闲退出。此时 CGEventTap 同样消亡，而 Appshots 是被动监听者、永不主动发 RPC，所以没有任何东西会把守护进程重新拉起并重新 arm。socket `close` 处理器此前只 reject 挂起的 RPC：

```typescript
// 问题代码（computerUseManager.ts）
s.on('close', () => {
    this.sock = null;
    const err = new ComputerUseError({ code: 'helper_disconnected', message: 'computer-use daemon disconnected.' });
    for (const [id, p] of this.pending) {
        clearTimeout(p.timer);
        p.reject(err);
        this.pending.delete(id);
    }
    // ← 没有任何机制通知长生命周期功能（如 Appshots）守护进程已死亡
});
```

**修复**:
在 `computerUseManager` 增加 `onDisconnect()` 订阅通道，在 socket `close` 时广播。`appshotService` 订阅它：当检测到断连且 `currentHotkey != null` 时，延迟 1.5s（让死进程彻底退出、避免崩溃循环时的紧凑重启）后调用 `appshotMonitorStart` ——它会经 `ensureConnected` 重新拉起守护进程并重建 CGEventTap。该订阅在断连本身后**继续存活**（只在用户主动 disarm 时拆除），从而能应对每一次后续掉线。

为防止 App 退出时的竞态（teardown 期间守护进程被 kill 触发 `close` → 误触重新 arm），`disarm()` 改为**先**清空 `currentHotkey`、拆除断连监听，**再** await 停止 RPC。

```typescript
// 修复代码（computerUseManager.ts）
private disconnectListeners = new Set<() => void>();

onDisconnect(listener: () => void): () => void {
    this.disconnectListeners.add(listener);
    return () => this.disconnectListeners.delete(listener);
}

// s.on('close', ...) 内追加：
for (const listener of this.disconnectListeners) {
    try { listener(); } catch (e) { process.stderr.write(`[computer-use] disconnect listener threw: ${String(e)}\n`); }
}
```

```typescript
// 修复代码（appshotService.ts）
private handleDaemonDisconnect(): void {
    if (this.currentHotkey == null) return;          // 未 arm / 已主动 disarm
    if (this.rearmScheduled) return;                  // 去抖
    this.rearmScheduled = true;
    setTimeout(() => {
        this.rearmScheduled = false;
        const hotkey = this.currentHotkey;
        if (hotkey == null) return;
        void computerUseManager.appshotMonitorStart(hotkey)
            .then(result => {
                if (result.started) { this.lastError = null; }
            })
            .catch(err => process.stderr.write(`[appshot] re-arm failed: ${String(err)}\n`));
    }, 1500);
}
```

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **热键使用一段时间后失效** | 严重 | 配置后 ~15min（无其它 computer-use 活动）守护进程空闲退出，热键静默失效 |
| **状态误导** | 高 | 设置页仍显示热键已启用，但底层 tap 已随守护进程消亡 |
| **守护进程崩溃后不自愈** | 中 | 非空闲退出（崩溃/被 kill）同样导致热键失效且不自动恢复 |

## 经验教训

### 1. 临时性守护进程不能承载持久后台服务，除非显式声明"在用"
idle-shutdown 是合理的资源回收策略，但前提是"空闲"的判定要覆盖**所有**真实在用的能力。被动监听器（CGEventTap、文件监视、socket 订阅）不产生入站流量，极易被"按 RPC 活跃度判空闲"的逻辑误杀。

**行动项**: 为守护进程的 idle 判定建立"在用能力清单"，任何长生命周期能力 arm 时必须把守护进程标记为活跃。

### 2. 进程内承载的能力，必须有断连后的重新 arm 路径
任何"住在子进程里"的长生命周期能力，都要假设子进程会死，并提供 reconnect→re-arm 的自愈路径——尤其当该能力本身是被动的、不会主动触发重连时。

**行动项**: 凡是依赖守护进程内状态的功能，断连事件都必须有显式订阅者负责重建状态。

## 相关文档

- `computer-use/src/Daemon.swift` — idle timer 增加 armed-monitor 守卫
- `computer-use/src/BareModifierMonitor.swift` — `currentHotkeyName()` 暴露当前 arm 状态
- `electron/tools/computerUseManager.ts` — `onDisconnect()` 断连通道
- `electron/services/appshotService.ts` — 断连后重新 arm + disarm 竞态加固
- `postmortem/133-appshots-hotkey-daemon-routing.md` — 初次 arm、线程模型、路由白屏（不同根因）
- `postmortem/134-appshots-animation-targeting.md` — fly-to-composer 动画落点
