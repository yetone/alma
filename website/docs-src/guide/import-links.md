# Provider Import Links

A vendor or relay can hand its users a ready-made provider as a link.
Opening one brings up Alma on **Settings → Providers** with a
confirmation dialog: the provider's name, the address your key would
go to, and the models. Nothing is saved until you press **Add
Provider**, and importing never overwrites a provider you already
have — if one already points at the same address, the dialog offers
to update it instead.

Alma accepts the same parameter spellings as Magpie's and CC Switch's
import links, so a relay that already builds one of those only has to
swap the scheme.

## Magpie-style

```
alma://import?name=Acme%20Relay&chat=https://api.acme.example/v1&anthropic=https://api.acme.example&key=sk-…
alma://import?preset=deepseek&key=sk-…
```

| Parameter | Meaning |
| --- | --- |
| `name` | the provider's name; required without a `preset` |
| `id` | its id; derived from the name when absent, and made unique on import |
| `key` | the API key; the user pastes one in the dialog when absent |
| `preset` | a built-in provider id (`openai`, `anthropic`, `deepseek`, `openrouter`, …); its name and endpoint are used |
| `chat` | OpenAI Chat Completions base URL (`…/v1`) |
| `responses` | OpenAI Responses base URL (`…/v1`) |
| `anthropic` | Anthropic Messages base URL (the root, without `/v1`) |
| `gemini` | Google Gemini API base URL (`…/v1beta`) |
| `models` | model ids to enable, comma separated |
| `website` | the vendor's site (https), shown in the dialog |
| `icon` | a built-in brand icon id |
| `enabled` | `false` imports the provider switched off |

Alma stores one base URL and API format per provider, so a link
offering several formats asks which one to import; import the link
again to add another. Without `models`, Alma fetches the provider's
model list after saving and enables what it finds (the dialog has a
switch for that).

## CC Switch-style

```
alma://v1/import?resource=provider&name=Acme%20Relay&endpoint=https://api.acme.example&apiKey=sk-…&apiFormat=anthropic&model=claude-sonnet-5
```

`resource` must be `provider`. `endpoint` is the base URL (the first
of a comma-separated list), `apiKey` the key, and `apiFormat` one of
`anthropic`, `openai_chat`, `openai_responses` or `gemini_native`;
without it, `app=claude` means Anthropic, `app=codex` Responses and
`app=gemini` Gemini. `model`, `haikuModel`, `sonnetModel`,
`opusModel` and `fableModel` become the enabled models, `homepage`
and `icon` are shown as above, and `enabled=false` imports switched
off. Usage scripts and balances have no Alma equivalent and are
ignored.

## Safety

Base URLs must be https; plain http is accepted only to this machine
or the local network, and the dialog says so. A link cannot carry
credentials in its endpoint, run anything, or save a provider without
the confirmation dialog — but a link does contain the API key, so
treat it like the key itself and only open import links from sources
you trust.
