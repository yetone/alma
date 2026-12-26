# 服务商导入链接

厂商或中转站可以把一个配好的服务商做成链接发给用户。打开链接后，
Alma 会跳到**设置 → 服务商**并弹出确认框：服务商名称、Key 将发送
到的地址、模型列表。点击**添加服务商**之前不会保存任何内容；导入
也不会覆盖已有服务商——如果已有服务商指向同一地址，确认框会提供
「更新已有服务商」的选项。

Alma 接受与 Magpie、CC Switch 导入链接相同的参数写法，已经在生成
那两种链接的中转站只需换掉 scheme。

## Magpie 风格

```
alma://import?name=Acme%20Relay&chat=https://api.acme.example/v1&anthropic=https://api.acme.example&key=sk-…
alma://import?preset=deepseek&key=sk-…
```

| 参数 | 含义 |
| --- | --- |
| `name` | 服务商名称；没有 `preset` 时必填 |
| `id` | 服务商 id；缺省时由名称生成，导入时自动避开已有 id |
| `key` | API Key；缺省时由用户在确认框里粘贴 |
| `preset` | 内置服务商 id（`openai`、`anthropic`、`deepseek`、`openrouter` 等），使用其名称和地址 |
| `chat` | OpenAI Chat Completions 地址（`…/v1`） |
| `responses` | OpenAI Responses 地址（`…/v1`） |
| `anthropic` | Anthropic Messages 地址（根地址，不带 `/v1`） |
| `gemini` | Google Gemini API 地址（`…/v1beta`） |
| `models` | 要启用的模型 id，逗号分隔 |
| `website` | 厂商网站（https），在确认框中展示 |
| `icon` | 内置品牌图标 id |
| `enabled` | `false` 表示导入后不启用 |

Alma 每个服务商只存一个地址和一种 API 格式，所以链接提供多种格式
时确认框会让用户选择导入哪一种；需要另一种时再导入一次。没有
`models` 时，Alma 会在保存后拉取服务商的模型列表并全部启用（确认
框里有开关可以关掉）。

## CC Switch 风格

```
alma://v1/import?resource=provider&name=Acme%20Relay&endpoint=https://api.acme.example&apiKey=sk-…&apiFormat=anthropic&model=claude-sonnet-5
```

`resource` 必须是 `provider`。`endpoint` 是地址（逗号分隔多个时取
第一个），`apiKey` 是 Key，`apiFormat` 取 `anthropic`、
`openai_chat`、`openai_responses`、`gemini_native` 之一；不写时按
`app` 推断：`app=claude` 为 Anthropic、`app=codex` 为 Responses、
`app=gemini` 为 Gemini。`model`、`haikuModel`、`sonnetModel`、
`opusModel`、`fableModel` 会成为启用的模型，`homepage`、`icon`
同上，`enabled=false` 表示导入后不启用。用量脚本和余额在 Alma 里
没有对应功能，会被忽略。

## 安全

地址必须是 https；明文 http 只接受本机或局域网地址，确认框会明确
提示。链接不能在地址里携带凭据、不能执行任何东西、也不能绕过确认
框保存服务商——但链接里包含 API Key 本身，请像对待 Key 一样对待
它，只打开可信来源的导入链接。
