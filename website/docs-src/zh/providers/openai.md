# OpenAI

OpenAI 提供 GPT 系列模型，包括 GPT-4o、GPT-4 和 GPT-3.5。

## 设置

1. 从 [platform.openai.com/api-keys](https://platform.openai.com/api-keys) 获取 API 密钥
2. 在 Alma 中，前往 **设置** → **提供商**，选择 **OpenAI**
3. 粘贴 API 密钥，会自动保存并启用
4. 点击 **模型** 旁的 **获取**，打开你要用的模型

## 可用模型

常用模型包括：

| 模型 | 描述 | 上下文窗口 |
|------|------|------------|
| gpt-4o-mini | GPT-4o 的更小、更快、更经济版本 | 128K |
| gpt-4o | 旗舰模型，多模态 | 128K |
| gpt-4-turbo | 上一代旗舰模型 | 128K |
| gpt-4 | 原版 GPT-4 | 8K |
| gpt-3.5-turbo | 快速且经济 | 16K |
| o1-preview | 推理模型（深度思考） | 128K |
| o1-mini | 较小的推理模型 | 128K |

## 配置选项

### Base URL
官方 OpenAI API 留空。为以下情况设置自定义 URL：
- OpenAI 兼容代理
- 自托管模型
- 区域端点

### Organization ID
如果你的 API 密钥属于多个组织，请指定要使用的组织 ID。

## 功能

### 视觉
GPT-4o 和 GPT-4-turbo 支持图像输入。在消息中附加图像进行视觉分析。

### 工具
OpenAI 模型完全支持 Alma 的工具系统，包括文件操作、网页搜索等。

### JSON 模式
请求结构化 JSON 输出，用于解析和自动化。

## 定价

请参阅 [OpenAI 定价](https://openai.com/pricing) 了解当前费率。成本基于：
- 输入 tokens（你的消息）
- 输出 tokens（AI 响应）
- 图像输入（视觉模型）

## 故障排除

### "Invalid API Key"（无效的 API 密钥）
- 在 [platform.openai.com](https://platform.openai.com) 验证密钥
- 检查密钥中是否有多余空格
- 确保密钥未被撤销

### "Rate Limited"（速率限制）
- 你已超出使用层级限制
- 等待几分钟或升级计划
- 考虑使用较小的模型

### "Model Not Found"（找不到模型）
- 该模型可能在你所在地区不可用
- 在 OpenAI 控制台检查模型可用性
- 尝试重新获取模型
