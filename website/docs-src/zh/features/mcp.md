# MCP 集成

通过 Model Context Protocol (MCP) 服务器扩展 Alma 功能。

## 什么是 MCP？

MCP（Model Context Protocol）是一个开放协议，允许 AI 应用与外部服务和数据源交互。通过 MCP 服务器，Alma 可以：

- 访问第三方 API
- 连接数据库
- 与其他工具集成

## 安装 MCP 服务器

### 从市场
1. 打开 **设置** → **MCP**
2. 浏览可用服务器
3. 点击 **安装**

### 手动添加
1. 打开 **设置** → **MCP**
2. 点击 **添加服务器**
3. 配置服务器设置

## 配置

### 服务器类型

**stdio**：本地进程
```json
{
  "command": "npx",
  "args": ["-y", "@modelcontextprotocol/server-filesystem"]
}
```

**SSE**：远程服务器
```json
{
  "url": "https://example.com/mcp"
}
```

### 环境变量
某些服务器需要 API 密钥或其他配置：
```json
{
  "env": {
    "API_KEY": "your-key"
  }
}
```

### 连接同一台电脑上的 Magpie

启动 [Magpie](https://github.com/yetone/magpie)，为需要的功能配置服务商。在 Alma 打开 **设置 → MCP 服务器 → 添加服务器**，选择 **远程**，传输协议保留 **Streamable HTTP**。给每项需要的服务取不同的名称，将下表的路径拼在网关地址（通常是 `http://127.0.0.1:3425`）后面。如果网关要求认证，在 **请求头** 中填写网关所需的认证信息。请勿将密钥写入网址或聊天。

| 路径 | 可查看的工具 |
| --- | --- |
| `/mcp/magpie/image` | `generate_image` 可以生图，传入 `reference_images` 可以修图。`generate_video` 可以生成视频。如果返回任务编号，用它作为 `id` 调用 `generation_result` 查询结果，避免重复生成。 |
| `/mcp/magpie/vision` | `analyze_image` 可以描述图片。允许读取本机文件时，`read_video` 接收绝对路径，返回抽取的视频帧和可用的音频。 |
| `/mcp/magpie/web-search` | `web_search` 搜索网页，`web_fetch` 读取指定网址。 |

先查看服务器的工具列表。如果也希望 Alma 的内置搜索使用 Magpie，在 **设置 → 网络搜索** 中选择 **MCP 服务器**，再选刚添加的搜索服务。工具调用失败时，Alma 可能会改用自己的搜索方式。

本机网关仍可能将提示词、搜索词和媒体交给收费的云端服务商。只使用你同意分享的文件。测试视频时，可以用一段同时含有视觉标记和口令的短片。客户端需要把图片和音频都转给支持这两种输入的模型。仅凭工具返回的文字，无法确认模型看到了什么、听到了什么。

在 **设置 → 语音** 中单独配置语音功能。需要转写时，先打开 **启用语音输入**，就能看到服务商设置。朗读可以单独选择服务商。

为需要的功能分别选择 **OpenAI 兼容**，将 **Base URL** 设为网关地址加上 `/v1`，在 **模型** 中填入对应的模型 ID。如果网关要求密钥，请在相应功能的 **API Key** 栏填写。转写调用 `/v1/audio/transcriptions`，朗读调用 `/v1/audio/speech`，两者都不经过 MCP。

## 使用 MCP 工具

MCP 工具与内置工具一样使用：

1. 安装 MCP 服务器后，其工具自动可用
2. 工具以 `serverName__toolName` 格式显示
3. AI 可以自动选择使用

### 为 Alma 声明工具输出安全模式

Alma 会在某些情况下压缩 MCP 工具的大输出，以节省 token。如果某个 MCP 工具的结果必须保持精确不变，可以显式声明。

支持的模式：

- `exact`：保持结果原样
- `compact`：允许 Alma 压缩大文本字段
- `passthrough`：完全跳过压缩

推荐方式：在 MCP 工具的 `_meta["alma/outputSafetyMode"]` 中声明：

```json
{
  "name": "read_repo_file",
  "description": "精确读取仓库文件内容",
  "_meta": {
    "alma/outputSafetyMode": "exact"
  }
}
```

兜底方式：在 description 中添加指令：

```json
{
  "name": "read_repo_file",
  "description": "精确读取仓库文件内容 [alma-output-safety: exact]"
}
```

对于源代码原文、ID、后续步骤要程序化消费的结构化结果，使用 `exact`。对于日志、搜索结果、网页正文这类允许有损截断的文本，才使用 `compact`。

## 流行的 MCP 服务器

| 服务器 | 功能 |
|--------|------|
| filesystem | 文件系统访问 |
| github | GitHub API 集成 |
| postgres | PostgreSQL 数据库访问 |
| slack | Slack 消息发送 |

## 故障排除

### 服务器无法启动
- 检查命令和参数
- 验证依赖是否已安装
- 查看日志获取错误信息

### 工具不可用
- 确保服务器已启用
- 检查服务器是否成功连接
- 在工具选择器中启用 MCP 工具
