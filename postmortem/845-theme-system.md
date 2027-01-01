# Postmortem: Theme 主题系统问题

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-845 |
| **严重级别** | P2 - 中 (视觉问题，功能可用) |
| **影响范围** | 使用 Base46 主题或自定义主题的用户 |
| **发生时间** | 2025-12-25 ~ 2025-12-29 |
| **持续时间** | 约 4 天 |
| **修复 Commits** | 18 个 |

## 事故描述

主题系统存在多个视觉和交互问题：

1. **系统主题模式检测失败**：选择"跟随系统"时，始终显示浅色主题
2. **Base46 浅色主题颜色映射错误**：浅色主题显示为深色
3. **文本对比度不足**：静音文本在某些主题下几乎不可见
4. **边框可见性差**：输入框和分隔线几乎看不见
5. **主题编辑器 UI 问题**：保存按钮不可点击，预览内容被裁剪
6. **自定义主题选择状态错误**：当前选中的主题显示不正确

## 时间线

| 日期 | 问题类型 | Commit 数 |
|------|---------|----------|
| 12-25 | 系统主题模式检测 | 1 |
| 12-29 | Base46 颜色映射 | 5 |
| 12-29 | 文本对比度 | 2 |
| 12-29 | 边框可见性 | 3 |
| 12-29 | 主题编辑器 UI | 2 |
| 12-29 | 预览组件布局 | 5 |
| 12-29 | 选择状态管理 | 3 |

## 根因分析

### 核心问题 1: 系统主题模式检测 (`401c734`)

**文件**: 7 个组件文件

**问题**：当用户选择"跟随系统"时，应用存储 `theme: "system"`。组件检查 `theme === 'dark'`，这在 `theme` 为 `"system"` 时总是返回 `false`。

```typescript
// 问题代码
const { theme } = useTheme();
const isDark = theme === 'dark'; // theme="system" 时总是 false

// 修复代码
const { effectiveTheme } = useTheme();
const isDark = effectiveTheme === 'dark'; // 正确解析系统偏好
```

**影响的组件**：
- CodeRenderer.tsx
- FilePreview.tsx
- HtmlRenderer.tsx
- MermaidRenderer.tsx
- ReactRenderer.tsx
- ScriptRenderer.tsx
- TerminalContainer.tsx

### 核心问题 2: Base46 浅色主题颜色映射 (`7cb20e9`)

**文件**: `src/themes/base46/mapping.ts`

**问题**：Base46 主题使用**反转的命名约定**：
- 深色主题：`black` = 深色背景，`white` = 浅色文本
- 浅色主题：`black` = 浅色背景（最亮颜色！），`white` = 深色文本

原始映射对两种主题类型使用相同的颜色分配，导致浅色主题有深色背景。

```typescript
export function mapBase46ToCSS(theme: Base46Theme): CSSVariables {
    const { base_30, type } = theme;
    const isLight = type === 'light';

    if (isLight) {
        // 浅色主题使用反转命名
        return {
            '--background': base_30.black,  // 最亮颜色
            '--foreground': base_30.white,  // 最深用于文本
        };
    }
    // 深色主题映射（标准）
    return { /* ... */ };
}
```

### 核心问题 3: 文本对比度不足 (`08df707`, `4e51688`)

**问题**：`--muted-foreground` 映射到 `grey_fg`，与 `one_bg3`（静音背景）对比度不足。在某些主题（如 Catppuccin）中，文本几乎不可见。

**修复演进**：
1. 首次尝试：改为 `light_grey` - 改善但不一致
2. 最终修复：使用 `white` 加 60% 透明度

```typescript
// 最终方案 - 60% 透明度的白色确保可靠对比度
'--muted-foreground': `${base_30.white}99`,
```

### 核心问题 4: 边框可见性 (`91f4710`, `e7ccc32`, `ddad283`)

**问题**：边框颜色使用 `line`（仅 7% 对比度），输入框和侧边栏胶囊几乎不可见。

**修复**：
- 深色主题：使用 `grey`（30% 前景混合）
- 浅色主题：使用前景色加 20% 透明度

```typescript
// 深色主题
'--border': base_30.grey,

// 浅色主题
'--border': `${base_30.white}20`,
```

### 核心问题 5: 浅色主题悬停状态 (`d787bf8`)

**问题**：浅色主题使用 `green` 作为 `--accent`（悬停背景），过于鲜艳，与 Alma 的设计语言不一致。

**修复**：
```typescript
// 修复前
'--accent': base_30.green,  // 鲜艳绿色

// 修复后
'--accent': base_30.black2, // 类似 #EAEAEB 的柔和浅灰
```

### 核心问题 6: 主题编辑器 UI (`6b188a4`, `f62adea`)

**问题 1**：对话框布局导致保存按钮被推到屏幕外。

**修复**：添加适当的 flex 布局约束：
```tsx
<DialogContent className="... overflow-hidden">
    <DialogHeader className="shrink-0">
    <div className="... overflow-auto">  {/* 可滚动内容 */}
    <DialogFooter className="shrink-0">
```

**问题 2**：混淆的"内部名称"字段需要用户手动填写。

**修复**：从显示名称自动生成：
```typescript
const generateInternalName = (display: string): string => {
    return display
        .toLowerCase()
        .replace(/[^a-z0-9\s-]/g, '')
        .replace(/\s+/g, '-');
};
```

### 核心问题 7: 自定义主题选择状态 (`a4fef32`, `03e49a8`, `35ca2ee`)

**问题**：
1. 使用自定义主题时，"Default" 仍显示为选中
2. 自定义主题卡片不能完全点击选择
3. 加载自定义主题后不重新应用

**修复**：
```tsx
// 添加 customThemeSelected prop 区分状态
<ThemeSection customThemeSelected={isCustomTheme(currentDarkTheme)} />

// 卡片变为按钮，编辑/删除使用 stopPropagation
<button onClick={onSelect}>
    <Button onClick={e => { e.stopPropagation(); onEdit(); }}>

// 添加 customThemes 到 effect 依赖
useEffect(() => {
    applyBase46Theme(themeName ?? null);
}, [effectiveTheme, ..., customThemes]);
```

## 引起事故的原因

| 问题 | 根因 |
|------|------|
| 系统主题检测 | 使用 `theme` 而非 `effectiveTheme` |
| 颜色映射 | Base46 命名约定与直觉相反 |
| 对比度 | 颜色选择未考虑可访问性 |
| UI 布局 | CSS 溢出未正确处理 |
| 状态管理 | 多个状态源未同步 |

## 修复事故的 Commits（主要）

| Commit | 描述 |
|--------|------|
| `401c734` | 使用 effectiveTheme |
| `7cb20e9` | 修复浅色主题颜色映射 |
| `08df707` / `4e51688` | 改善文本对比度 |
| `91f4710` / `e7ccc32` / `ddad283` | 改善边框可见性 |
| `6b188a4` | 修复对话框布局 |
| `03e49a8` | 加载后重新应用主题 |

## 用户影响

| 影响类型 | 描述 |
|---------|------|
| **系统主题失效** | "跟随系统"始终显示浅色 |
| **浅色主题变深色** | Base46 浅色主题完全错误 |
| **文本不可读** | 某些主题下文本几乎不可见 |
| **UI 元素消失** | 边框和分隔线看不见 |
| **无法保存主题** | 保存按钮被隐藏 |

## 经验教训

### 1. 主题命名约定需要文档化

Base46 的反转命名约定（浅色主题中 `black` 是最亮颜色）是意外的，需要明确文档。

**行动项**: 为所有第三方主题格式编写映射文档。

### 2. 系统主题需要正确解析

存储的 `theme` 值和实际使用的 `effectiveTheme` 是不同的概念。

**行动项**: 在 ThemeContext 中明确区分这两个概念，添加类型安全。

### 3. 颜色对比度需要验证

手动选择颜色映射容易出错。应该自动验证对比度。

**行动项**: 添加 WCAG 对比度检查到主题验证流程。

### 4. 透明度是可靠的对比度解决方案

使用前景色加透明度比选择特定颜色更可靠，因为它自动适应背景。

**行动项**: 建立使用透明度的颜色系统最佳实践。

## 预防措施

### 短期

- [ ] 添加主题视觉回归测试
- [ ] 实现对比度自动检查
- [ ] 记录 Base46 颜色映射规则

### 长期

- [ ] 建立主题预览的自动化测试
- [ ] 实现 WCAG 对比度验证
- [ ] 创建主题创建向导

## 颜色映射参考

### Base46 深色主题映射
```
--background: black (深色背景)
--foreground: white (浅色文本)
--muted-foreground: white + 60% 透明度
--border: grey
--accent: one_bg3
```

### Base46 浅色主题映射
```
--background: black (最亮 - 反转!)
--foreground: white (最深 - 反转!)
--muted-foreground: white + 60% 透明度
--border: white + 20% 透明度
--accent: black2 (柔和灰色)
```

## 相关文档

- `src/themes/base46/mapping.ts` - 颜色映射
- `src/contexts/ThemeContext.tsx` - 主题上下文
- `src/components/settings/ThemeSettings.tsx` - 设置 UI
- `src/components/settings/ThemePreview.tsx` - 预览组件
