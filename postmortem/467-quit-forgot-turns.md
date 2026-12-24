# Postmortem: 退出或更新导致对话轮次丢失

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-467 |
| **严重级别** | P1 - 高 (长任务在退出/更新后中断且用户无感知，需手动恢复) |
| **影响范围** | 使用 Go 服务的桌面端与 `alma-server`；由外部 Agent（ACP）执行的长任务；启用 Telegram Bot 或存在慢速 MCP 服务器的用户；运行超过 2 小时的轮次 |
| **发生时间** | 2026-12-25 01:48:08 ~ 2026-12-25 01:54:40 +0800（修复提交时间） |
| **持续时间** | 修复提交间隔约 6 分 32 秒；缺陷自 Go 服务接管恢复逻辑后持续存在 |
| **修复 Commits** | 2 个 |

## 事故描述

在退出应用、更新应用或重启 `alma-server` 时，服务器应当在下一次启动时自动恢复上次被中断的对话轮次。恢复机制依赖 `chat_threads.is_generating = 1` 标志位：被中断的轮次没有机会清理自己的标志，下次启动时被识别为“需要恢复”。

但 Go 服务在关闭流程中存在一个竞态：关闭时先停止 Agent，Agent 的轮次会以“ACP connection closed”结束，并写入 `is_generating = 0`。这个写入是否成功落库，取决于数据库是否已经关闭：

- 如果没有任何慢服务，数据库立即关闭，写入失败，标志保持 1，下次启动会恢复；
- 如果存在 Telegram channel 或慢速 MCP 服务器，关闭流程会等待最多 3 秒，轮次的收尾写入提前落库，标志变为 0，下次启动就看不到需要恢复的轮次。

因此问题表现为“部分聊天在更新后停下来，必须手动告诉它继续”。更隐蔽的是，恢复逻辑还会跳过 `updated_at` 超过 2 小时的线程，而 `updated_at` 是在轮次开始时写入的；一个已经运行超过 3 小时的任务，在被切断的那一刻就已经“太老”，永远不会被恢复。

另一个相关问题是：启用 Telegram Bot 时，每次退出都要等满 3 秒。Telegram 的 `getUpdates` 长轮询会被服务端保持最多 15 秒，而当前网络请求没有随上下文取消，导致退出流程长期等待。这不仅是体验问题，也扩大了上述数据库竞态的窗口。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-12-25 01:48:08 | 修复主问题：退出/更新后运行中的对话轮次在下次启动时恢复 | `303407e57` |
| 2026-12-25 01:54:40 | 修复退出缓慢：Telegram Bot 长轮询不再拖满退出等待 | `788d30d19` |

## 根因分析

### 总体背景：恢复机制依赖 `is_generating` 标志位

下次启动时，服务器通过查询 `chat_threads.is_generating = 1` 来识别上次被中断的轮次。被切断的轮次如果没来得及清理自己的标志，就会被恢复。问题在于，关闭流程让部分轮次“来得及”清理了标志，从而逃过了恢复机制。

---

### 问题 1: Go 服务关闭流程未在停止服务前记录运行中的轮次

**文件**: `server-go/internal/server/server.go`, `server-go/internal/server/g51_keep.go`

**问题**：Go 版本的 `stopServices` 在停止所有服务后直接关闭数据库。ACP Agent 的轮次在服务停止过程中会自然结束，并写入 `is_generating = 0`。如果数据库此时还没关闭，这个写入就会成功，导致下次启动时丢失恢复依据。

旧 Node 服务有 `keepGeneratingAcrossShutdown`，会在关闭数据库前重新为被切断的轮次写入 `is_generating = 1`。Go 移植时只接管了启动恢复逻辑（G51），没有接管退出时保留标志的逻辑。

```go
// 问题代码：stopServices 关闭数据库时没有保留运行中轮次的标志
func (s *Server) stopServices(budget time.Duration) {
	var (
		mu      sync.Mutex
		pending = map[string]time.Time{}
	)
	// ... 停止 telegram / acp / mcp 等服务 ...
	s.dbMu.Lock()
	if s.db != nil {
		s.db.Close()
		s.db = nil
	}
	s.dbMu.Unlock()
}
```

**修复**：在 `stopServices` 开始停止任何服务之前，先调用 `runningThreads()` 记录当前正在运行的轮次；等数据库关闭后，再用独立连接把这些轮次的 `is_generating` 重新置回 1，并把 `updated_at` 更新为退出时间。

```go
// 修复代码：在停止服务前记录运行中的轮次
func (s *Server) stopServices(budget time.Duration) {
	cutOff := s.runningThreads() // before anything below ends them (g51_keep.go)
	// ...
	s.closeDatabase(cutOff)
}
```

```go
// g51_keep.go：关闭服务器数据库后，在独立连接上重新保留运行中轮次
func keepGenerating(path string, ids []string, now time.Time) {
	if len(ids) == 0 {
		return
	}
	if _, err := os.Stat(path); err != nil {
		return // no database to leave it in: never make one here
	}
	db, err := store.Open(path)
	if err != nil {
		log.Printf("[StartupRecovery] could not flag %d interrupted turn(s) for resume: %v", len(ids), err)
		return
	}
	defer db.Close()
	stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
	kept := 0
	for _, id := range ids {
		if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1, updated_at = ? WHERE id = ?`, stamp, id); err != nil {
			log.Printf("[StartupRecovery] could not keep thread %s flagged for resume: %v", id, err)
			continue
		}
		kept++
	}
	log.Printf("[StartupRecovery] %d interrupted turn(s) left flagged for resume on next start", kept)
}
```

关键点：用户主动停止的轮次不会出现在 `runningThreads()` 中，因此不会被错误地重新标记为 `is_generating = 1`。

---

### 问题 2: 恢复窗口使用轮次开始时间，导致超过 2 小时的任务不会被恢复

**文件**: `server-go/internal/server/g51_keep.go`

**问题**：恢复逻辑会跳过 `updated_at` 超过 2 小时的线程。旧的 `updated_at` 是在轮次开始时写入的，所以一个已经运行 3 小时的轮次，在被退出切断的那一刻就已经超过了恢复窗口。

**修复**：`keepGenerating` 在退出时不仅重新设置 `is_generating = 1`，还把 `updated_at` 更新为退出时间，使恢复窗口从退出时刻开始计算。

```go
// 修复代码：updated_at 使用退出时间，而不是轮次开始时间
stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
for _, id := range ids {
    if _, err := db.Exec(`UPDATE chat_threads SET is_generating = 1, updated_at = ? WHERE id = ?`, stamp, id); err != nil {
        // ...
    }
}
```

---

### 问题 3: Telegram `getUpdates` 长轮询不随上下文取消，拖慢退出并扩大竞态窗口

**文件**: `server-go/internal/providers/export.go`, `server-go/internal/telegram/poll.go`, `server-go/internal/telegram/telegram.go`, `server-go/internal/server/server.go`

**问题**：`providers.NetRequest` 有意忽略上下文取消，以模拟 Node 的 `networkFetch` 行为。Telegram 的 `getUpdates` 长轮询会被 Telegram Bot API 保持最多 15 秒。停止 Bot 时，程序会等待这次长轮询结束，导致每次退出都耗尽 3 秒关闭预算。

这不仅造成退出缓慢，还让前面描述的数据库竞态更容易发生：退出流程等待 Telegram 长轮询时，Agent 收尾写入有充足时间落库，从而清除 `is_generating = 1`。

```go
// 问题代码：NetRequest 不随 ctx 取消
func NetRequest(ctx context.Context, db func() *sql.DB, resolve func(ctx context.Context, target string) (string, error), method, url string, headers []Header, body []byte) (*FetchResult, error) {
	if resolve == nil {
		resolve = func(context.Context, string) (string, error) { return "", nil }
	}
	res, err := (&netFetcher{DB: db, ResolveSystemProxy: resolve}).Do(ctx, method, url, headers, body)
	if errors.Is(err, errUnported) || errors.Is(err, errSystemProxy) {
		return nil, ErrUnportedFetch
	}
	return res, err
}
```

```go
// 问题代码：长轮询使用 OwnedFetch，无法随上下文取消
fetch := rt.cfg.Fetch
if p.owned {
    fetch = rt.cfg.OwnedFetch
}
for ctx.Err() == nil {
    res, err := fetch(ctx, "net", "POST", u, []providers.Header{{Name: "Content-Type", Value: "application/json"}}, getUpdatesBody(jsonUndefinedToNull(offset)))
    // ...
}
```

**修复**：新增 `NetRequestAbortable`，仅对需要随调用方上下文一起结束的请求启用取消语义；`NetRequest` 保持原有行为。Telegram 的 `getUpdates` 长轮询改用可取消版本。

```go
// 修复代码：新增可取消版本
func NetRequest(ctx context.Context, db func() *sql.DB, resolve func(ctx context.Context, target string) (string, error), method, url string, headers []Header, body []byte) (*FetchResult, error) {
	return netRequest(ctx, db, resolve, method, url, headers, body, false)
}

// NetRequestAbortable is NetRequest that ends when ctx does. NetRequest
// goes on without its caller, as Node's networkFetch without a signal.
func NetRequestAbortable(ctx context.Context, db func() *sql.DB, resolve func(ctx context.Context, target string) (string, error), method, url string, headers []Header, body []byte) (*FetchResult, error) {
	return netRequest(ctx, db, resolve, method, url, headers, body, true)
}

func netRequest(ctx context.Context, db func() *sql.DB, resolve func(ctx context.Context, target string) (string, error), method, url string, headers []Header, body []byte, abortable bool) (*FetchResult, error) {
	if resolve == nil {
		resolve = func(context.Context, string) (string, error) { return "", nil }
	}
	res, err := (&netFetcher{DB: db, ResolveSystemProxy: resolve, Cancelable: abortable}).Do(ctx, method, url, headers, body)
	// ...
}
```

```go
// 修复代码：getUpdates 单独使用可取消的 PollFetch
fetch := rt.cfg.Fetch
if p.owned {
    fetch = rt.cfg.PollFetch
}
```

```go
// 修复代码：PollFetch 使用 NetRequestAbortable
PollFetch: func(ctx context.Context, _, method, u string, headers []providers.Header, body []byte) (*providers.FetchResult, error) {
    return providers.NetRequestAbortable(ctx, s.DB, s.systemProxy, method, u, headers, body)
},
```

修复后，Telegram Bot 停止时 `getUpdates` 会随上下文立即结束。测试表明：真实服务器配合一个会保持请求的 Bot API 桩，修复前退出需要 3 秒，修复后不到 1 秒。修改 Telegram 设置时同样会重启 Bot，此前也会等待 5 秒。

---

### 竞态复现

**复现条件**：

1. 启动真实服务器；
2. 使用一个不会结束的 Agent 桩，启动回复；
3. 配置一个会忽略输入结束的 MCP 服务器；
4. 两个聊天都在运行，其中一个 `updated_at` 设为 3 小时前；
5. 发送 `SIGTERM`，然后再次启动。

**结果**：

| | 退出后的标志位 | 恢复的线程 |
|---|---|---|
| 修复前 | 0, 0 | 0 / 2 |
| 修复后 | 1, 1 | 2 / 2 |

如果没有慢速 MCP 服务器，修复前的旧构建也能恢复它的聊天。这正是为什么问题表现为“部分聊天”而不是全部。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `303407e57` | fix(server): chats cut off by a quit or an update go on at the next start — 退出前记录运行中轮次；关闭数据库后重新标记 `is_generating=1`；`updated_at` 更新为退出时间 |
| `788d30d19` | fix(server): quitting with a Telegram bot on no longer waits out its long poll — 新增 `NetRequestAbortable`；Telegram `getUpdates` 长轮询随上下文取消，退出从满 3 秒降到 1 秒内 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **任务中断** | 严重 | 退出、更新或重启后，运行中的外部 Agent（ACP）轮次可能在下次启动时不被恢复，用户必须手动点击继续 |
| **时间损失** | 高 | 运行超过 2 小时的任务即使被切断，旧恢复逻辑也会因为 `updated_at` 太老而跳过，用户长时间任务白跑 |
| **行为不确定** | 高 | 是否恢复依赖于退出时是否存在慢速服务，用户无法预期重启后的行为 |
| **退出体验** | 中 | 启用 Telegram Bot 后，每次退出都被迫等待满 3 秒；修改 Telegram 设置时等待 5 秒 |
| **数据一致性** | 高 | 数据库关闭与轮次收尾写入之间存在竞态，`is_generating` 状态不可靠 |

## 经验教训

### 1. 功能迁移到新进程或新语言时，必须同步迁移退出路径

旧的 Node 服务在退出前会调用 `keepGeneratingAcrossShutdown`，这是恢复机制的一半。Go 移植只接管了启动时的恢复逻辑，没有接管退出时的标志保留逻辑，导致“只在没有慢服务时工作”。

**行动项**：在迁移进程时，建立“进入路径 + 退出路径”的完整检查清单，逐项对比旧实现与新实现。

### 2. 关闭流程的测试必须包含慢速服务

旧的关闭测试没有包含 Telegram channel 或慢速 MCP 服务器，因此无法暴露数据库关闭与轮次收尾写入之间的竞态。没有慢服务时，数据库立即关闭，写入失败，标志恰好保持为 1，测试因此通过。

**行动项**：为关闭流程添加包含慢速 Telegram Bot 和慢速 MCP 服务器的集成测试，覆盖“慢服务存在”与“慢服务不存在”两种路径。

### 3. 长寿命网络请求需要明确取消语义

`NetRequest` 有意忽略上下文取消，这是为兼容 Node 的 `networkFetch` 行为。但 Telegram 的 `getUpdates` 长轮询会保持最多 15 秒，如果不使用可取消版本，停止 Bot 时就会被迫等待。

**行动项**：审计所有可能被服务端长时间保持的请求（如长轮询、流式请求），为它们显式选择 `NetRequestAbortable` 或等价取消机制。

### 4. 恢复时间窗口应从“中断时间”计算，而不是“开始时间”

恢复逻辑用 `updated_at` 判断线程是否超过 2 小时窗口。旧行为中 `updated_at` 是轮次开始时间，导致长时间运行的任务在恢复时被当成“过期”跳过。退出时更新 `updated_at` 为退出时间，才使恢复窗口从切断时刻开始计算。

**行动项**：对所有恢复、超时和窗口计算逻辑检查时间锚点，确保它们使用中断时间或退出时间，而不是请求开始时间。

## 预防措施

### 短期

- [ ] 添加关闭流程集成测试，覆盖慢速 Telegram Bot 和慢速 MCP 服务器场景
- [ ] 审计所有长期持有的网络请求，确认是否需要可取消版本
- [ ] 为 `stopServices` 添加运行中轮次快照机制，确保在任何关闭路径中都先记录 `runningThreads`
- [ ] 验证用户主动停止的轮次不会被重新标记为 `is_generating = 1`

### 长期

- [ ] 将关闭流程编排抽象为显式状态快照：关闭前记录运行状态，关闭数据库后统一恢复
- [ ] 统一恢复机制的时间锚点，文档化 `updated_at` 在退出、启动、任务开始等不同场景下的语义
- [ ] 添加端到端测试，覆盖“运行超过 2 小时的任务在更新后恢复”的完整路径
- [ ] 为外部 Agent、Telegram、MCP 等慢速服务建立标准关闭超时与取消策略

## 相关文档

- `server-go/internal/server/g51_keep.go` - 关闭前记录运行中轮次；关闭数据库后重新标记 `is_generating`
- `server-go/internal/server/server.go` - `stopServices` 调用 `runningThreads` 与 `closeDatabase`；注册 `PollFetch`
- `server-go/internal/server/g51_keep_test.go` - 关闭后恢复标志的集成测试
- `server-go/internal/providers/export.go` - `NetRequest` 与新增 `NetRequestAbortable`
- `server-go/internal/providers/export_abort_test.go` - 可取消网络请求测试
- `server-go/internal/telegram/poll.go` - `getUpdates` 长轮询改用 `PollFetch`
- `server-go/internal/telegram/telegram.go` - `Config` 新增 `PollFetch`
- `postmortem/466-quit-forgot-the-turns-it-cut-off.md` - 内部事故复盘文档
- `electron/startupRecovery.ts` - Node 旧实现的 `keepGeneratingAcrossShutdown` 参考逻辑（未在本次 Go 修改中直接变更）