# TrustedRouter

[TrustedRouter](https://trustedrouter.com?utm_source=alma) serves models from many vendors through one OpenAI-compatible API.

## Setup

1. Get an API key from [trustedrouter.com](https://trustedrouter.com/console/api-keys?utm_source=alma)
2. In Alma, go to **Settings** → **Providers**
3. Select **TrustedRouter** and click **Enable**
4. Enter your API key
5. Click **Fetch Models** and turn on the models you want

A key that starts with `sk-tr-` also selects TrustedRouter by itself in the home screen's quick setup.

## Available Models

Alma reads the model list from `https://api.trustedrouter.com/v1/models`, so new models show up the next time you fetch. Model IDs start with their vendor, for example `anthropic/claude-sonnet-5.5`, and the model picker groups them by it.

## Request Header

The provider is created with one custom header, `X-Title: Alma`, which tells TrustedRouter which app a request comes from.
