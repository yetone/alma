# Postmortem: 插件系统架构重构

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-847 |
| **严重级别** | P2 - 中等 (功能性缺陷) |
| **影响范围** | 所有使用插件提供商的用户和插件系统 UI 交互功能 |
| **发生时间** | 2026-01-13 ~ 2026-01-14 |
| **持续时间** | 约 26 小时 |
| **修复 Commits** | 2 个 |

## 事故描述

插件系统在架构设计上存在两个主要问题：

1. **插件提供商支持不完整**：系统在处理插件提供商时缺乏统一的抽象层，导致在执行压缩操作、测试提供商、获取模型等功能时出现"Summary model provider not found or disabled"错误。插件提供商无法被正确识别和使用。

2. **插件 UI 交互功能缺失**：插件系统的用户界面交互功能（快速选择、确认对话框、通知）仅有占位符实现，无法为插件提供实际的 UI 交互能力，严重影响插件的用户体验。

这些问题导致插件系统功能不完整，用户无法正常使用插件提供商进行 AI 模型操作，也无法通过插件获得完整的交互体验。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 01-13 23:54 | 实现插件 UI 交互功能（快速选择、确认对话框、通知） | `9e5c7b0` |
| 01-14 02:15 | 添加统一提供商抽象层支持插件提供商 | `150cb33` |

## 根因分析

### 问题 1: 插件提供商缺乏统一抽象层

**文件**: `electron/ai-model.ts`, `electron/database-sqlite.ts`, `electron/server.ts`

**问题**：系统中多个模块直接调用 `getProviderById()` 获取数据库提供商，完全忽略了插件提供商的存在。这导致插件提供商无法被识别，在压缩、测试、获取模型等操作中失败。

```typescript
// 问题代码 - 只能获取数据库提供商
const provider = databaseService.getProviderById(providerId);
if (!provider || !provider.enabled) {
    return null;
}
```

**修复**：引入 `UnifiedProvider` 接口和 `getUnifiedProvider()` 函数，提供统一的提供商抽象层，同时处理数据库提供商和插件提供商。

```typescript
// 修复代码 - 统一处理两种提供商
export interface UnifiedProvider {
    id: string;
    type: string;
    enabled: boolean;
    models?: StoredProviderModel[];
    isPlugin: boolean;
    dbProvider?: Provider;
}

export async function getUnifiedProvider(providerId: string): Promise<UnifiedProvider | null> {
    if (isPluginProvider(providerId)) {
        const isAuth = await providerRegistry.isAuthenticated(providerId);
        if (!isAuth) {
            return null;
        }
        const sdkType = providerRegistry.getSDKType(providerId);
        return {
            id: providerId,
            type: sdkType ?? 'openai',
            enabled: true,
            isPlugin: true,
        };
    } else {
        const provider = databaseService.getProviderByIdFromDatabaseOnly(providerId);
        if (!provider || !provider.enabled) {
            return null;
        }
        return {
            id: provider.id,
            type: provider.type,
            enabled: provider.enabled,
            models: provider.models,
            isPlugin: false,
            dbProvider: provider,
        };
    }
}
```

### 问题 2: 函数命名不当导致误用

**文件**: `electron/database-sqlite.ts`

**问题**：`getProviderById()` 函数名具有误导性，开发者容易误认为它能获取所有类型的提供商，实际上只能获取数据库提供商。

```typescript
// 问题代码 - 函数名具有误导性
getProviderById(id: string): Provider | undefined {
    if (!this.db) {
        throw new Error('Database not initialized');
    }
    return this.db.select().from(providers).where(eq(providers.id, id)).get();
}
```

**修复**：将函数重命名为 `getProviderByIdFromDatabaseOnly()` 并添加详细的警告注释，防止未来的误用。

```typescript
// 修复代码 - 明确函数用途并添加警告
/**
 * Get a provider by ID from DATABASE ONLY.
 *
 * ⚠️ WARNING: This does NOT include plugin providers!
 * For most use cases, use `getUnifiedProvider()` from ai-model.ts instead,
 * which handles both database providers AND plugin providers.
 *
 * Only use this method when you specifically need database-only operations
 * (e.g., updating provider config, importing settings).
 */
getProviderByIdFromDatabaseOnly(id: string): Provider | undefined {
    if (!this.db) {
        throw new Error('Database not initialized');
    }
    return this.db.select().from(providers).where(eq(providers.id, id)).get();
}
```

### 问题 3: 服务端缺乏插件提供商处理逻辑

**文件**: `electron/server.ts`

**问题**：测试提供商和获取提供商模型的 API 端点只处理数据库提供商，不支持插件提供商，导致插件提供商无法被正确测试和使用。

```typescript
// 问题代码 - 只处理数据库提供商
const provider = databaseService.getProviderById(providerId);
if (!provider) {
    return res.status(404).json({ error: 'Provider not found' });
}
```

**修复**：在相关 API 端点添加插件提供商检测和处理逻辑。

```typescript
// 修复代码 - 支持插件提供商
// Check if this is a plugin provider first
if (providerRegistry.isPluginProvider(providerId)) {
    return this.testPluginProvider(res, providerId, requestedModelId);
}

// Check if this is a plugin provider
if (providerRegistry.isPluginProvider(providerId)) {
    try {
        const models = await providerRegistry.getModels(providerId);
        const sdkType = providerRegistry.getSDKType(providerId);
        
        const modelsWithCapabilities = await Promise.all(
            models.map(async m => ({
                id: m.id,
                name: m.name || m.id,
                capabilities: await getModelCapabilitiesForApi(m.id, sdkType),
                autoDetectedCapabilities: await getModelCapabilitiesForApi(m.id, sdkType),
            }))
        );
        
        return res.json({
            data: modelsWithCapabilities.map(m => m.id),
            models: modelsWithCapabilities,
        });
    } catch (error) {
        console.error('Error getting plugin provider models:', error);
        return res.status(500).json({ error: 'Failed to get plugin provider models' });
    }
}
```

### 问题 4: 插件 UI 交互功能仅有占位符实现

**文件**: `electron/plugins/context.ts`

**问题**：插件系统的 `showQuickPick()` 和 `showConfirmDialog()` 函数仅返回占位符值，无法提供真实的用户交互功能。

```typescript
// 问题代码 - 占位符实现
async showQuickPick<T>(items: QuickPickItem<T>[], quickPickOptions?: QuickPickOptions): Promise<T | undefined> {
    void items;
    void quickPickOptions;
    // TODO: Implement via IPC to renderer
    logger.warn('showQuickPick not yet implemented');
    return undefined;
}

async showConfirmDialog(message: string, confirmOptions?: ConfirmOptions): Promise<boolean> {
    void message;
    void confirmOptions;
    // TODO: Implement via IPC to renderer
    logger.warn('showConfirmDialog not yet implemented');
    return false;
}
```

**修复**：通过 IPC 通信实现完整的 UI 交互功能，包括请求-响应处理机制。

```typescript
// 修复代码 - 完整的 IPC 实现
async showQuickPick<T>(items: QuickPickItem<T>[], quickPickOptions?: QuickPickOptions): Promise<T | undefined> {
    logger.info('showQuickPick called with options:', quickPickOptions);
    
    ensureQuickPickHandler();
    
    return new Promise(resolve => {
        const requestId = `quick-pick-${Date.now()}-${Math.random().toString(36).substr(2, 9)}`;
        
        pendingQuickPickRequests.set(requestId, resolve);
        
        const allWindows = BrowserWindow.getAllWindows();
        const request = {
            requestId,
            items: items.map(item => ({
                label: item.label,
                description: item.description,
                detail: item.detail,
                value: item.value,
            })),
            title: quickPickOptions?.title,
            placeholder: quickPickOptions?.placeholder,
            canSelectMany: quickPickOptions?.canSelectMany,
        };
        
        for (const window of allWindows) {
            if (!window.isDestroyed()) {
                window.webContents.send('plugin-quick-pick-show', request);
            }
        }
    });
}
```

### 问题 5: 命令执行查找逻辑不完整

**文件**: `electron/plugins/context.ts`

**问题**：插件命令执行时只检查直接 ID 匹配，不支持带插件前缀的命令查找，导致某些命令无法正确执行。

```typescript
// 问题代码 - 查找逻辑不完整
const handler = registeredCommands.get(id) || globalCommandRegistry.get(id);
if (!handler) {
    throw new Error(`Command not found: ${id}`);
}
```

**修复**：实现多层级命令查找逻辑，支持带插件前缀的命令。

```typescript
// 修复代码 - 完整的查找逻辑
const fullId = `${plugin.id}.${id}`;
const handler =
    registeredCommands.get(id) || registeredCommands.get(fullId) || globalCommandRegistry.get(id) || globalCommandRegistry.get(fullId);
if (!handler) {
    throw new Error(`Command not found: ${id}`);
}
```

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `150cb33` | 添加统一提供商抽象层，支持插件提供商在所有操作中正常工作 |
| `9e5c7b0` | 实现完整的插件 UI 交互功能，包括快速选择、确认对话框和通知 |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **功能缺失** | 高 | 插件提供商无法用于 AI 模型操作和工具功能 |
| **用户体验差** | 高 | 插件无法提供交互式用户界面，功能受限 |
| **错误提示** | 中 | 出现"Summary model provider not found"等误导性错误 |
| **开发者困惑** | 中 | API 命名不清晰导致开发者误用函数 |

## 经验教训

### 1. 统一抽象层的重要性

在支持多种数据源（数据库提供商和插件提供商）时，应该从设计初期就建立统一的抽象层，避免在各个模块中分别处理不同类型的提供商。这样可以确保所有功能对不同类型的提供商都有一致的支持。

**行动项**: 审查所有涉及提供商操作的代码，确保使用统一抽象层。

### 2. API 命名的明确性

函数命名应该准确反映其功能范围，避免产生误导。当函数只处理特定类型的数据时，应该在命名中明确体现，并添加详细的文档说明。

**行动项**: 建立 API 命名规范，要求函数名准确反映其功能范围。

### 3. 渐进式功能实现的风险

当系统架构包含未完全实现的功能时，应该确保这些功能不会影响已有功能的正常使用。占位符实现应该提供明确的错误信息，而不是静默返回无效值。

**行动项**: 建立功能完整性检查清单，确保新功能不影响现有功能。

### 4. 跨进程通信的一致性

在 Electron 应用中，主进程和渲染进程之间的 IPC 通信需要完整的请求-响应机制设计。应该建立标准的 IPC 通信模式，包括请求生成、处理器注册和响应处理。

**行动项**: 制定 IPC 通信标准模式，建立相应的工具函数库。

## 预防措施

### 短期

- [ ] 对所有使用提供商的 API 端点进行测试，确保插件提供商支持正常
- [ ] 添加插件 UI 交互功能的集成测试
- [ ] 审查代码库中其他可能存在类似抽象层缺失的模块

### 长期

- [ ] 建立统一的数据源抽象框架，支持未来新的提供商类型
- [ ] 实现插件系统的完整 E2E 测试覆盖
- [ ] 建立代码审查检查清单，防止类似的架构缺陷

## 相关文档

- `electron/ai-model.ts` - 统一提供商抽象层实现
- `electron/database-sqlite.ts` - 数据库提供商接口重构
- `electron/server.ts` - 服务端插件提供商支持
- `electron/plugins/context.ts` - 插件上下文和 UI 交互实现
- `electron/preload.ts` - IPC 通信桥接层
- `src/App.tsx` - 应用程序主组件
- `src/components/PluginConfirmModal.tsx` - 插件确认对话框组件
- `src/components/PluginNotificationListener.tsx` - 插件通知监听器
- `src/components/PluginQuickPickModal.tsx` - 插件快速选择模态框