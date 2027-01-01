# Postmortem: WebFetch/WebSearch 反爬虫检测问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-846 |
| **严重级别** | P1 - 高 (核心功能受影响) |
| **影响范围** | 使用网页搜索和抓取功能的用户 |
| **发生时间** | 2025-12-25 ~ 2025-12-30 |
| **持续时间** | 约 5 天 |
| **修复 Commits** | 13 个 |

## 事故描述

WebFetch 和 WebSearch 工具遭遇多个网站的反爬虫检测，导致：

1. **窗口焦点被抢占**：搜索窗口打断用户工作
2. **隐藏窗口被检测**：使用 `show: false` 触发反爬虫
3. **Google 登录被阻止**：自动化指纹被检测
4. **内容提取失败**：动态页面内容未完全加载
5. **Session Cookie 不共享**：调试窗口登录后抓取仍无权限
6. **中国社交平台特殊处理**：小红书等需要专门适配

## 时间线

| 日期 | 事件 | Commit |
|------|------|--------|
| 12-25 | 搜索窗口抢夺焦点 | `1911687` |
| 12-25 | 等待 app ready | `281939e` |
| 12-30 | WebFetch 窗口离屏显示 | `c17664d` |
| 12-30 | 使用 defaultSession 共享 cookies | `fe1aa09` |
| 12-30 | 等待页面完全加载 | `4474662` |
| 12-30 | 使用 webRequest API 追踪网络 | `9906165` |
| 12-30 | 添加调试日志和后备提取 | `4ddfee2` |
| 12-30 | 站点特定提取优先 | `739d77f` |
| 12-30 | 恢复离屏窗口模式 | `9664848` |
| 12-30 | 小红书跳过内容提取 | `3426442` |
| 12-30 | ESM 模块 require.resolve | `48604c7` |
| 12-30 | 添加反检测脚本 | `1ec0079` |
| 12-30 | 移除 UA 伪装 | `56662fa` |

## 根因分析

### 问题 1: 窗口焦点和可见性 (`1911687`, `c17664d`)

**问题**：
- 搜索窗口正常显示会抢夺焦点
- 使用 `show: false` 触发反爬虫检测

**解决方案**：离屏透明窗口

```typescript
// 创建时配置
const searchWindow = new BrowserWindow({
    x: -99999,
    y: -99999,
    opacity: 0,
    show: false,
});

// 显示但不抢夺焦点
searchWindow.showInactive();
searchWindow.setIgnoreMouseEvents(true);

// CAPTCHA 检测时变为可见
if (captchaDetected) {
    searchWindow.setOpacity(1);
    searchWindow.setIgnoreMouseEvents(false);
    searchWindow.center();
    searchWindow.moveTop();
    searchWindow.focus();
}
```

### 问题 2: Google 登录被阻止 (`1ec0079`, `56662fa`)

**问题**：Google 检测自动化指纹：
- `navigator.webdriver` 属性为 `true`
- 缺少 `window.chrome` 对象
- User-Agent 与浏览器指纹不匹配

**初始尝试**：注入反检测脚本

```javascript
Object.defineProperty(navigator, 'webdriver', {
    get: () => undefined,
    configurable: true
});

if (!window.chrome) {
    window.chrome = {
        runtime: {},
        loadTimes: function() {},
        csi: function() {},
        app: {}
    };
}
```

**最终方案**：移除 UA 伪装

Google 检测到 User-Agent 声称是 Chrome，但浏览器指纹暴露是 Electron 的**不匹配**。解决方案是对登录窗口使用原生 Electron UA：

```typescript
// 搜索窗口仍可使用 UA 伪装（不需要登录）
// 登录窗口使用原生 Electron UA
// 注意: 不要对登录窗口伪装 UA - Google 检测不匹配并阻止登录
```

### 问题 3: Session Cookie 不共享 (`fe1aa09`)

**问题**：WebFetch 工具和调试窗口使用不同的 session，调试窗口登录的 cookies 对 WebFetch 不可用。

**修复**：

```typescript
webPreferences: {
    session: session.defaultSession, // 显式使用默认 session
}
```

### 问题 4: 动态内容未加载 (`4474662`, `9906165`)

**问题**：固定 3 秒等待对 SPA 和懒加载内容不够。

**修复**：智能等待策略

```typescript
// 使用 Electron webRequest API 追踪网络请求
ses.webRequest.onBeforeRequest({ urls: ['*://*/*'] }, () => {
    pendingRequests++;
    lastNetworkActivity = Date.now();
});

// 等待条件：
// 1. document.readyState === 'complete'
// 2. 无待处理网络请求
// 3. DOM 稳定（1.5 秒无变化）
// 4. 最大等待 20 秒
```

**阈值**：
- 网络空闲：2 秒无活动
- DOM 稳定：1.5 秒无变化
- 最大等待：20 秒

### 问题 5: 内容提取失败 (`4ddfee2`, `739d77f`)

**问题**：
- Readability 在某些页面静默失败
- 站点特定提取在 DOM 清理后运行，移除了需要的元素

**修复**：

1. 添加详细日志和后备提取
2. 重新排序提取逻辑：
   - 首先尝试站点特定提取
   - 仅对非站点特定页面移除无关元素
   - 然后尝试 Readability
   - 最后回退到 body 内容

```typescript
// 后备选择器
const selectors = ['main', 'article', '[role="main"]', '.content', '#content', '.post', '.article'];
```

### 问题 6: 小红书特殊处理 (`3426442`)

**问题**：小红书页面内容提取导致错误且不必要。

**修复**：搜索结果已包含足够信息，跳过内容提取：

```typescript
if (searchEngine === 'xiaohongshu') {
    return filtered.map(result => ({
        title: result.title,
        url: result.url,
        snippet: result.snippet,
    }));
}
```

### 问题 7: ESM 模块兼容性 (`48604c7`)

**问题**：ESM 模块中 `require.resolve` 不可用。

**修复**：使用 `createRequire` 创建的 `_require`：

```typescript
const readabilityPath = _require.resolve('@mozilla/readability/Readability.js');
```

## 反爬虫检测挑战总结

| 挑战 | 检测方法 | 解决方案 |
|------|---------|---------|
| 隐藏窗口 | 检查窗口是否可见 | 离屏 + `showInactive()` |
| Headless 检测 | 检查 `navigator.webdriver` | 覆盖返回 `undefined` |
| 缺失浏览器 API | 检查 `window.chrome` | 注入假对象 |
| UA 不匹配 | 比较 UA 与浏览器指纹 | 登录时使用原生 Electron UA |
| 焦点抢夺 | 窗口创建时获取焦点 | 使用 `showInactive()` |
| 内容提前提取 | 动态内容未加载 | 网络空闲 + DOM 稳定检测 |
| Session 隔离 | Cookie 不共享 | 显式使用 `defaultSession` |

## 用户影响

| 影响类型 | 描述 |
|---------|------|
| **工作中断** | 搜索窗口抢夺焦点 |
| **搜索失败** | 网站阻止自动化访问 |
| **内容空白** | 动态内容未加载 |
| **登录无效** | Cookie 不共享 |
| **Google 登录失败** | 自动化指纹被检测 |

## 经验教训

### 1. 反爬虫检测是多层的

修复一个指纹往往暴露另一个。Google 特别检查 UA 与指纹的不匹配。

**行动项**: 建立反爬虫检测的知识库。

### 2. 登录和抓取分离

登录窗口需要看起来合法（原生 UA），而抓取窗口可以使用 UA 伪装。

**行动项**: 明确区分登录窗口和抓取窗口的配置。

### 3. 离屏窗口优于隐藏窗口

使用 `show: false` 触发反爬虫检测，但定位在 `(-99999, -99999)` 加 `opacity: 0` 可以避免。

**行动项**: 建立 Electron 窗口的反检测最佳实践。

### 4. 智能等待优于固定延迟

使用网络请求追踪和 DOM 稳定性检测比任意超时更可靠。

**行动项**: 在所有网页抓取中使用智能等待策略。

### 5. 站点特定提取顺序重要

站点特定提取应该在通用清理前运行，以保留需要的元素。

**行动项**: 记录内容提取的执行顺序。

## 预防措施

### 短期

- [ ] 添加反爬虫检测的集成测试
- [ ] 记录各主要网站的特殊要求
- [ ] 添加内容提取的调试模式

### 长期

- [ ] 建立网站兼容性测试套件
- [ ] 实现自动 CAPTCHA 检测和用户通知
- [ ] 考虑使用真实浏览器指纹服务

## 窗口配置参考

### 抓取窗口（离屏不可见）
```typescript
{
    x: -99999,
    y: -99999,
    opacity: 0,
    show: false,
    webPreferences: {
        session: session.defaultSession,
    }
}
// 创建后调用
window.showInactive();
window.setIgnoreMouseEvents(true);
```

### 登录/调试窗口（可见）
```typescript
{
    // 默认位置和大小
    webPreferences: {
        session: session.defaultSession,
        // 不伪装 User-Agent
    }
}
```

## 相关文档

- `electron/tools/webSearch.ts` - 搜索工具
- `electron/tools/webFetch.ts` - 抓取工具
- [Electron BrowserWindow](https://www.electronjs.org/docs/latest/api/browser-window)
- [Electron webRequest API](https://www.electronjs.org/docs/latest/api/web-request)
