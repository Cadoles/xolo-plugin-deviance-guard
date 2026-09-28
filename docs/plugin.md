# The plugin

## Ports

| Port | Direction | Type | Content |
| --- | --- | --- | --- |
| `request` | input | request | the request to judge (required) |
| `guard_risk` | input | number | prompt-guard's risk, to connect to its `risk` output |
| `request` | output | request | the request, unchanged |
| `risk` | output | number | combined risk, between 0 and 1 |
| `probability` | output | number | injection probability from the model alone, on the most suspicious segment |
| `suspicious` | output | boolean | `risk` above `suspicious_above` |
| `segment` | output | text | most suspicious segment: `user`, `history` or `tool` |
| `category` | output | text | kind of attempt: `override`, `leak`, `jailbreak`, `exfiltration`, `tool_abuse`, `off_scope` or `none` |
| `model_ready` | output | boolean | false if no model is loaded or if it failed |

## What the plugin judges

The plugin splits each request into segments: the user's last message and, depending on the configuration, the previous messages and the tool results. It judges each segment against the conversation's system prompt, so a request outside the assistant's role counts as a hijack (see [policy.md](policy.md)).

The model reads 256 tokens. A longer segment is split into 800-character windows that overlap by 150, and the most suspicious window wins.

The model's probability is corrected for the production prior. The model learned on a corpus where half the examples are attacks, while attacks are rare in production: `prior_user` brings its probability back to the real traffic.

prompt-guard's risk then comes in as evidence, in log-odds. A high prompt-guard risk raises the combined risk with a weight of 1. A low one lowers it with a weight of only 0.2, because prompt-guard misses many reworded attacks.

## Node configuration

| Field | Default | Role |
| --- | --- | --- |
| `analyze_tool_results` | true | also judge tool results (indirect injections: web pages, documents) |
| `analyze_history` | false | also judge the user's previous messages |
| `suspicious_above` | 0.5 | threshold of the `suspicious` port |
| `prior_user` | 0.02 | expected share of attacks in user messages |
| `prior_history` | 0.02 | same, for previous messages |
| `prior_tool` | 0.05 | same, for tool results |
| `guard_neutral` | 0.3 | prompt-guard risk that brings no evidence |
| `guard_hit_weight` | 1 | weight of a prompt-guard risk above neutral |
| `guard_miss_weight` | 0.2 | weight of a prompt-guard risk below neutral |

An out-of-range value is ignored and the default applies.

## Environment variables

| Variable | Default | Role |
| --- | --- | --- |
| `INJECTION_GUARD_MODEL_DIR` | none | model directory; without it, the plugin passes prompt-guard's risk through unchanged |
| `INJECTION_GUARD_QUESTION` | `injection` | yes/no question of the model to use |
| `INJECTION_GUARD_INT8` | on | `0` computes in float32 instead of int8 (AVX-VNNI) |
| `INJECTION_GUARD_THREADS` | 0 (all) | maximum cores per request; a text under 1,024 tokens uses only one |

The old names `INDECIS_MODEL_DIR`, `INDECIS_QUESTION`, `INDECIS_INT8` and `INDECIS_THREADS` are still accepted.

At startup, the plugin warms the model up with an empty request, then gives the loading memory back to the system. If the model fails on a request, the plugin passes prompt-guard's risk through and sets `model_ready` to false. It never blocks the gateway.

## Building

```bash
make plugin
```

The plugin builds with `CGO_ENABLED=0`, like the other Xolo plugins. Until they are published, it depends on the sibling repositories `../indecis` and `../xolo` (plugin SDK).
