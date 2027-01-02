# Anthropic

Anthropic 提供 Claude 系列模型，以乐于助人、无害和诚实的行为著称。

## 设置

1. 从 [console.anthropic.com](https://console.anthropic.com) 获取 API 密钥
2. 在 Alma 中，前往 **设置** → **提供商**，选择 **Anthropic**
3. 粘贴 API 密钥，会自动保存并启用
4. 点击 **模型** 旁的 **获取**，打开你要用的模型

## 可用模型

| 模型 | 描述 | 上下文窗口 |
|------|------|------------|
| claude-sonnet-4 | 智能与速度的最佳平衡 | 200K |
| claude-haiku-4-5 | 快速且经济 | 200K |
| claude-opus-4 | 最强大的 Claude 模型 | 200K |

## 配置选项

### Base URL
官方 Anthropic API 留空。可以为代理服务使用自定义 URL。

## 功能

### 深度思考
Claude 支持深度思考（推理）功能来处理复杂问题：

1. 在聊天工具栏中启用 **深度思考**
2. 选择努力级别：低、中、高
3. Claude 会在响应中展示推理过程

### 视觉
所有 Claude 3 模型都支持图像输入。附加图像用于：
- 文档分析
- 图像描述
- 视觉推理

### 工具
Claude 完全支持 Alma 的工具系统，具有出色的工具使用能力。

### 长上下文
Claude 的 200K 上下文窗口适合：
- 分析长文档
- 扩展对话
- 大型代码库

## Anthropic 特有功能

### 系统提示词
Claude 对系统提示词特别关注。使用它们来：
- 设定助手的角色
- 定义输出格式
- 建立指导方针

### 提示词缓存
Alma 支持 Claude 的提示词缓存，可以降低重复上下文的成本。

## 定价

请参阅 [Anthropic 定价](https://anthropic.com/pricing) 了解当前费率。

## 故障排除

### "Authentication Error"（认证错误）
- 在 console.anthropic.com 验证你的 API 密钥
- 确保密钥处于活动状态且有剩余额度

### "Content Filtered"（内容被过滤）
- Claude 具有强大的内容过滤器
- 重新措辞你的请求，使其更具体
- 避免潜在有害的请求

### "Context Length Exceeded"（超出上下文长度）
- 你的对话太长了
- 开始新对话或使用上下文压缩
