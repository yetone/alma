# Google Gemini

Google 的 Gemini 模型提供强大的多模态能力和有竞争力的定价。

## 设置

1. 从 [aistudio.google.com/apikey](https://aistudio.google.com/apikey) 获取 API 密钥
2. 在 Alma 中，前往 **设置** → **提供商**，选择 **Google Gemini**
3. 粘贴 API 密钥，会自动保存并启用
4. 点击 **模型** 旁的 **获取**，打开你要用的模型

## 可用模型

| 模型 | 描述 | 上下文窗口 |
|------|------|------------|
| gemini-2.0-flash-exp | 最新实验模型 | 1M |
| gemini-1.5-pro | 最强大的生产模型 | 2M |
| gemini-1.5-flash | 快速高效 | 1M |
| gemini-1.5-flash-8b | 最小最快的选项 | 1M |

## 功能

### 超大上下文窗口
Gemini 模型支持超长上下文：
- Gemini 1.5 Pro 最高支持 200 万 tokens
- 非常适合分析整个代码库或书籍

### 多模态
Gemini 原生支持：
- 文本
- 图像
- 音频
- 视频
- 代码

### 基础能力
Gemini 可以使用 Google 搜索进行信息检索，获取最新信息。

### 图像生成
部分 Gemini 模型可以直接生成图像。

## 配置

### Base URL
官方 Google AI API 留空。Google Cloud Vertex AI 使用不同的端点。

## 定价

Gemini 提供慷慨的免费额度和有竞争力的付费定价。请参阅 [Google AI 定价](https://ai.google.dev/pricing)。

## 故障排除

### "API Key Invalid"（API 密钥无效）
- 确保使用的是 Google AI Studio 密钥（不是 Cloud API 密钥）
- 在 aistudio.google.com 检查密钥

### "Model Not Available"（模型不可用）
- 部分模型有地区限制
- 尝试不同的模型变体

### "Safety Filter Triggered"（触发安全过滤）
- Gemini 有内置的安全过滤器
- 重新措辞你的请求
