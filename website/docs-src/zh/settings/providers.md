# 提供商设置

配置 AI 提供商和管理 API 密钥。

## 什么是提供商？

提供商是为 Alma 聊天功能提供支持的 AI 服务。你可以配置多个提供商并在它们的模型之间切换。

## 支持的提供商

### 内置提供商

| 提供商 | 描述 |
|--------|------|
| **OpenAI** | GPT-4、GPT-4o、GPT-3.5 模型 |
| **Anthropic** | Claude 3.5、Claude 3 模型 |
| **Google Gemini** | Gemini 1.5、Gemini 2.0 模型 |
| **DeepSeek** | DeepSeek Chat 和 Reasoning 模型 |
| **AiHubMix** | 多提供商聚合服务 |
| **GitHub Copilot** | 使用你的 Copilot 订阅 |
| **Claude 订阅** | 使用你的 Claude.ai 订阅 |

### 自定义提供商

添加任何 OpenAI 兼容的 API 端点作为自定义提供商。

## 添加提供商

### 内置提供商

1. 在列表中选择提供商
2. 粘贴你的 API 密钥，会自动保存并启用
3. 点击 **模型** 旁的 **获取**，打开你要用的模型

### 自定义提供商

1. 点击搜索框旁的 **+** → **添加自定义提供商**
2. 输入：
   - **提供商名称**：提供商的显示名称
   - **Base URL**：API 端点（如 `https://api.example.com/v1`）
   - **API Key**：你的认证密钥
3. 点击 **添加提供商**

## 管理提供商

### 启用/禁用

切换任何提供商的开关以启用或禁用它。禁用的提供商不会出现在模型选择器中。

### 编辑

在列表中选择提供商，直接修改即可，会自动保存。

### 删除

你自己添加的提供商，页面顶部有 **删除** 图标。

## 模型管理

### 查看模型

在列表中选择提供商，即可看到它的模型。

### 刷新模型

点击 **模型** 旁的 **获取**，从提供商获取最新的模型列表。

### 模型能力

模型显示能力徽章：
- **Vision**：可以处理图片
- **Tools**：支持函数调用
- **Reasoning**：扩展思考能力
- **Context**：Token 上下文窗口大小

### 启用/禁用模型

切换单个模型以控制哪些出现在模型选择器中。

## 提供商特定设置

### OpenAI
- 标准 API 密钥认证
- 支持所有 GPT 模型

### Anthropic
- 来自 console.anthropic.com 的 API 密钥
- 支持 Claude 模型

### Google Gemini
- 来自 Google AI Studio 的 API 密钥
- 支持 Gemini 模型

### GitHub Copilot
- 使用你现有的 Copilot 订阅
- 需要 GitHub 认证
- 不需要单独的 API 密钥

### Claude 订阅
- 使用你的 Claude.ai 订阅
- 基于会话的认证
- 不需要单独的 API 密钥

### 自定义提供商
- **Base URL**：完整 URL，如需要包含 `/v1`
- **使用 Max Completion Tokens**：为需要 `max_completion_tokens` 而非 `max_tokens` 的提供商启用

## 提示

- 保护好 API 密钥 - 永远不要分享
- 禁用未使用的提供商以简化模型选择器
- 在提供商 API 更新后使用刷新按钮
- 使用通用设置中的工具模型测试功能测试提供商
