# Postmortem: 聊天图片加载问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-743 |
| **严重级别** | P2 - 中等（用户体验 / 性能问题，无数据安全风险） |
| **影响范围** | iPhone 1.69、Android 10.96 及之前：打开带图片聊天且停留在底部的用户；桌面端 0.4.3148 及之前：首次启动欢迎页、加载团队头像的用户 |
| **发生时间** | 2026-12-28 05:33–05:40 +0800 |
| **持续时间** | 约 7 分钟（两个修复提交紧邻）；底层缺陷在对应版本中已长期存在 |
| **修复 Commits** | 2 个 |

## 事故描述

本次事故合并了两个独立但相关的媒体/图片加载问题，分别对应移动端和桌面端。

移动端：用户第一次打开带图片的聊天时，如果网络较慢，图片会一张张晚到。图片到齐后，聊天没有保持在最后一条消息上：最下面的消息部分被输入框挡住，或者整屏停在高出一截的地方。该问题在多平台出现。iPhone 模拟器测试中，6 次新装后打开有 3 次复现；Android 模拟器旧版 10.94 测试 2 次，2 次都复现。影响主聊天、侧边聊天和 agent 聊天。

桌面端：GitHub #720（yifjfgup）读代码时发现，欢迎页的影片和音乐下载全程握着一把全局锁，网络请求没有时限；一个卡住或缓慢的下载会永久阻塞后续所有媒体文件。团队页加载 Gravatar 头像同样没有超时，并且读取字节数没有上限。此外，Windows 和 Linux 无法播放欢迎页媒体，但仍会下载 FLAC 无损音频等大量无用数据。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-12-28 05:33:42 +0800 | fix(desktop-native): one slow download no longer holds the rest | `a78894fb6` |
| 2026-12-28 05:40:35 +0800 | fix(mobile): a chat stays at its end while its pictures arrive | `b8b19b574` |

## 根因分析

### 问题 1: iOS 布局中的系统滚动动画被误判为用户上滑

**文件**: `ios-native/Alma/Chat/ChatCollectionView.swift`

**问题**：

聊天打开时，列表行高先按约 240 点估算，随后逐行量出真实高度。当真实高度低于估算高度时，内容整体变短，页面会一时超出底部。此时 `UICollectionView` 会自己发起一段约 0.3 秒的滚动动画，将页面收回来（`_adjustContentOffsetIfNecessary` → `setContentOffset:animated:`）。但同一次布局中，已经人工把位置调对，这段动画因此多走了约 170 点。

更严重的是，动画每走一步，页面都在往上移，手指并没有触碰屏幕。`scrollViewDidScroll` 便把这段系统发起的位移当作用户向上滚动，于是关闭“停留在底部”。之后图片到达、页面再次变长，就没有任何逻辑再把用户带回底部。

修复前代码只调用 `super.layoutSubviews()`，没有区分布局期间的系统滚动，也没有限制系统带动画的 `setContentOffset`：

```swift
// 问题代码：布局期间系统可能发起带动画的 setContentOffset
} else if w > 0, lastLaidOutWidth == 0 {
    lastLaidOutWidth = w
}
super.layoutSubviews()
onLayoutPass?()
```

**修复**：

增加 `measuresRows` 标志，标记 UIKit 真正测量行高的布局阶段。在布局期间，如果系统要求带动画的 `setContentOffset`，强制改为非动画，让页面位置在当次布局中一次性确定，避免系统回弹动画再次移动内容：

```swift
// 修复代码：布局内禁用带动画滚动
private var measuresRows = false

override func layoutSubviews() {
    // ...
    let within = measuresRows
    measuresRows = true
    super.layoutSubviews()
    measuresRows = within
    onLayoutPass?()
}

override func setContentOffset(_ contentOffset: CGPoint, animated: Bool) {
    super.setContentOffset(contentOffset, animated: animated && !measuresRows)
}
```

### 问题 2: Android 图片从占位框变为真实尺寸时，当帧没有保持底部

**文件**: `android-native/app/src/main/java/me/yetone/alma/support/RemoteImage.kt`、`ChatView.kt`、`SideChatPage.kt`、`AgentPaneView.kt`

**问题**：

Android 端，图片下载完成前绘制的是 160×120 的占位框；下载完成后替换为真实比例，消息行随之变高。正在写回复时，每来一段文字都会重新定位到底部，因此不容易暴露问题；但回复早已写完的聊天没有这个动作，变高的部分会从输入框下面伸出去，使最后一条消息被遮挡。

修复前 `RemoteImage` 加载到图片后直接进入测量和布局，没有通知滚动层“行高即将变化”；`ChatView`、`SideChatPage`、`AgentPaneView` 也没有提供“保持底部”的当帧回调。

```kotlin
// 问题代码：图片到达后直接进入布局，未通知底部跟随逻辑
val img = image ?: ImageCache.cached(url, resolvedScope)
if (img != null) {
    val aspect = img.width.toFloat() / img.height.coerceAtLeast(1)
    // ...
}
```

**修复**：

在 `RemoteImage` 中定义 `LocalKeepsEnd` CompositionLocal，并在图片从无到有的那一刻通过 `SideEffect` 调用回调。这个回调发生在该帧测量之前，使聊天在图片变大的同一帧内重新钉住底部：

```kotlin
// 修复代码：图片刚到达时，在测量前请求保持底部
val LocalKeepsEnd = staticCompositionLocalOf<(() -> Unit)?> { null }

// RemoteImage 内
val keepsEnd = LocalKeepsEnd.current
val shown = remember(resolvedScope, url) { booleanArrayOf(img != null) }
SideEffect {
    if (img != null && !shown[0]) {
        shown[0] = true
        keepsEnd?.invoke()
    }
}
```

同时在三个聊天页面注入具体策略。主聊天和侧边聊天都增加了 `holdEnd`：

```kotlin
// ChatView / SideChatPage 中
val holdEnd = rememberUpdatedState {
    val gliding = memo.pinJob?.isActive == true
    if (gliding) memo.pinAgain = true
    if (follow && !memo.dragging && !gliding && !listState.isScrollInProgress) {
        listState.requestScrollToItem(pinIndex())
    }
}

// 提供 CompositionLocal
me.yetone.alma.support.LocalKeepsEnd provides remember { { holdEnd.value() } },
```

Agent 聊天使用相同的机制：

```kotlin
// AgentPaneView 中
me.yetone.alma.support.LocalKeepsEnd provides remember(list, glide) {
    {
        val n = list.layoutInfo.totalItemsCount
        if (n > 0 && following && !glide.on && !list.isScrollInProgress) {
            list.requestScrollToItem(n - 1, Int.MAX_VALUE / 2)
        }
    }
},
```

### 问题 3: 桌面端媒体下载使用全局锁且无超时，串行阻塞所有后续下载

**文件**: `desktop-native/internal/app/chatview_onboarding.go`、`desktop-native/internal/app/settings_team.go`、新增 `media_fetch.go`

**问题**：

桌面端旧的 `cvMediaFile` 将整个网络请求和文件写入过程放在 `sync.Mutex` 中：

```go
// 问题代码：全局锁贯穿 HTTP GET 和 io.Copy，无超时
var cvMediaMu sync.Mutex

func cvMediaFile(url string) (string, error) {
	// ...
	cvMediaMu.Lock()
	defer cvMediaMu.Unlock()
	if fi, err := os.Stat(p); err == nil && fi.Size() > 0 {
		return p, nil
	}
	resp, err := http.Get(url)
	// ...
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(tmp)
		return "", err
	}
	f.Close()
	return p, os.Rename(tmp, p)
}
```

由于 `http.Get` 没有超时，`io.Copy` 也没有读取上限或空闲超时，一个慢连接或挂起的连接会长期持有锁。随后的影片、音乐等媒体文件全部串行等待，甚至永久阻塞。

团队页拉取 Gravatar 头像同样存在问题：

```go
// 问题代码：无超时、无读取字节上限
resp, err := http.Get(fmt.Sprintf("https://gravatar.com/avatar/%s?s=%d&d=404", hash, px))
if err == nil {
    if resp.StatusCode == 200 {
        if b, err := io.ReadAll(resp.Body); err == nil {
            img, _ = ui.DecodeImage(b)
            releaseBitmapPixels(img)
        }
    }
    resp.Body.Close()
}
```

此外，欢迎页音频原先使用 36 MB 的 FLAC 文件，Windows 和 Linux 平台无法播放，却仍会下载。

**修复**：

引入 `media_fetch.go`，移除全局锁，改用独立临时文件和原子重命名；每个文件独立下载，不再互相等待。下载使用带 `context` 的请求和 `time.AfterFunc` 实现空闲超时：在 `mediaStall`（默认 30 秒）内没有任何字节到达则取消。头像下载限制 10 秒超时和 2 MiB 读取上限：

```go
// 修复代码：独立下载、空闲超时、临时文件与原子重命名
func mediaFile(dir, url string, stall time.Duration) (string, error) {
	p := filepath.Join(dir, mediaSum(url)+path.Ext(url))
	if mediaKept(p) {
		return p, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// 清理旧的未完成文件
	// ...
	f, err := os.CreateTemp(dir, filepath.Base(p)+".*.part")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	err = mediaFetch(f, url, stall)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", err
	}
	if err := os.Rename(f.Name(), p); err != nil && !mediaKept(p) {
		return "", err
	}
	return p, nil
}

func mediaFetch(w io.Writer, url string, stall time.Duration) error {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	quiet := time.AfterFunc(stall, func() { cancel(errMediaStalled) })
	defer quiet.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	// ...
	buf := make([]byte, 64<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			quiet.Reset(stall)
			if _, err := w.Write(buf[:n]); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.Join(err, context.Cause(ctx))
		}
	}
}
```

头像读取改为统一入口：

```go
// settings_team.go 中
if b := avatarBytes(gravatarURL(hash, px), avatarTimeout); b != nil {
    img, _ = ui.DecodeImage(b)
    releaseBitmapPixels(img)
}
```

同时，欢迎页音频从 FLAC 改为 AAC，音乐与影片合计从 41.0 MB 降至 10.0 MB；Windows 和 Linux 上 `cvMediaPlays = false`，不再下载不能播放的媒体。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `b8b19b574` | fix(mobile): a chat stays at its end while its pictures arrive |
| `a78894fb6` | fix(desktop-native): one slow download no longer holds the rest |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **聊天底部跟随失效** | 高 | 移动端图片晚到时，最后一条消息被输入框遮挡或整屏偏移 |
| **滚动状态污染** | 高 | iOS 系统布局回弹被误判为用户上滑，底部跟随被提前关闭 |
| **欢迎页媒体加载阻塞** | 高 | 桌面端一个缓慢/卡死下载会阻塞后续所有媒体，首次启动体验差 |
| **团队头像加载无上限** | 中 | Gravatar 请求可能长时间挂起或读取过大响应 |
| **带宽浪费** | 低 | Windows/Linux 下载无法播放的 FLAC/MP4，音频达 36 MB |
| **临时文件残留** | 低 | 旧逻辑中断可能留下 `.part` 文件 |

## 经验教训

### 1. “列表往上走了一点”不等于“用户向上翻”

系统在布局中也可能自己移动页面，并且可能是带动画的。iOS 的布局回弹被 `scrollViewDidScroll` 当作用户滚动，导致底部跟随状态被错误关闭。必须先弄清滚动是谁发起的。

**行动项**: 在滚动视图中增加布局阶段标志，区分系统布局位移与用户滚动；使用 lldb 给 `setContentOffset:animated:` 下断点，确认调用来源；审查所有依赖 `scrollViewDidScroll` 关闭“停留在底部”的逻辑。

### 2. 内容会自己变高的地方都要问：正停在底部的人还停在底部吗？

图片、公式、代码块等内容可能在异步加载完成后改变高度。对于停留在底部的用户，必须在高度变化的同一帧内重新保持底部，而不是等下一帧或下一次布局。

**行动项**: 将 `LocalKeepsEnd` 机制推广到所有会异步变高的内容；在 `RemoteImage` 之外，为公式渲染、代码块折叠等场景提供相同的当帧底部保持回调。

### 3. 网络 I/O 绝不能持有全局锁，必须有超时和大小上限

桌面端旧代码在全局锁内执行 `http.Get` 和 `io.Copy`，一个慢连接就会阻塞所有其他媒体下载。没有超时和读取上限的 HTTP 请求是典型的稳定性隐患。

**行动项**: 建立统一的媒体下载工具，要求每个文件独立下载、使用 context 取消、设置空闲超时和最大读取字节数，并通过临时文件加原子重命名避免半成品缓存。

## 预防措施

### 短期

- [ ] 将 `LocalKeepsEnd` 推广到所有异步变高内容（图片、公式、代码块）
- [ ] 为 iOS/Android 增加带图聊天晚到图片的自动化 UI 测试
- [ ] 为桌面端所有 HTTP 媒体请求接入带超时和大小限制的统一下载器
- [ ] 清理旧逻辑遗留的 `.part` 文件，并加入定期扫描

### 长期

- [ ] 抽象跨平台底部跟随组件，统一 `ChatView`、`SideChatPage`、`AgentPaneView` 的行为
- [ ] 在真实设备和慢网环境增加 E2E 测试，覆盖聊天图片晚到、欢迎页媒体加载和头像加载场景
- [ ] 审查所有全局锁与网络读取，形成 Code Review 检查清单；禁止在锁内执行网络 I/O

## 相关文档

- `android-native/app/src/main/java/me/yetone/alma/support/RemoteImage.kt` - 定义 `LocalKeepsEnd`，在图片到达时触发当帧底部保持
- `android-native/app/src/main/java/me/yetone/alma/chat/ChatView.kt` - 主聊天注入底部保持回调
- `android-native/app/src/main/java/me/yetone/alma/chat/SideChatPage.kt` - 侧边聊天注入底部保持回调
- `android-native/app/src/main/java/me/yetone/alma/agents/AgentPaneView.kt` - agent 聊天注入底部保持回调
- `ios-native/Alma/Chat/ChatCollectionView.swift` - 限制布局期间的系统带动画滚动
- `ios-native/AlmaTests/EndKeptTests.swift` - iOS 端防回弹回归测试
- `desktop-native/internal/app/media_fetch.go` - 新一代带超时、上限、独立临时文件的媒体下载器
- `desktop-native/internal/app/media_fetch_test.go` - 桌面端媒体下载器测试
- `desktop-native/internal/app/chatview_onboarding.go` - 欢迎页媒体 URL、平台可播放性与媒体配置
- `desktop-native/internal/app/settings_team.go` - 团队页头像下载改为统一安全入口
- `desktop-native/internal/app/chatview_media_darwin.go` / `chatview_media_other.go` - 平台媒体可播放性声明
- `postmortem/741-one-slow-download-held-the-rest.md` - 桌面端下载阻塞专项记录
- `postmortem/742-the-chat-let-go-of-its-end-while-pictures-came.md` - 移动端底部跟随专项记录