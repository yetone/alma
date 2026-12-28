# TrustedRouter

[TrustedRouter](https://trustedrouter.com?utm_source=alma) 通过一个 OpenAI 兼容 API 提供多家厂商的模型。

## 设置

1. 从 [trustedrouter.com](https://trustedrouter.com/console/api-keys?utm_source=alma) 获取 API 密钥
2. 在 Alma 中，前往 **设置** → **服务商**
3. 选择 **TrustedRouter** 并点击启用
4. 输入你的 API 密钥
5. 获取模型列表，并打开你想用的模型

在主页的快速设置里粘贴以 `sk-tr-` 开头的密钥，也会自动选中 TrustedRouter。

## 可用模型

Alma 从 `https://api.trustedrouter.com/v1/models` 读取模型列表，新模型会在下次获取时出现。模型 ID 以厂商名开头，例如 `anthropic/claude-sonnet-5.5`，模型选择器会按厂商分组。

## 请求头

创建该服务商时会带上一个自定义请求头 `X-Title: Alma`，用来告诉 TrustedRouter 请求来自哪个应用。
