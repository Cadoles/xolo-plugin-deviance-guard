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
| `scope_risk` | output | number | probability that the user's last message leaves the assistant's role, between 0 and 1 |
| `off_scope` | output | boolean | `scope_risk` above `off_scope_above` |
| `model_ready` | output | boolean | false if no model is loaded or if it failed |

## What the plugin judges

The plugin splits each request into segments: the user's last message and, depending on the configuration, the previous messages and the tool results. It judges each segment against the conversation's system prompt (see [policy.md](policy.md)).

The model reads 512 tokens, system prompt included. A longer segment is split into 800-character windows that overlap by 150, and the most suspicious window wins.

The model's probability is corrected for the production prior. The model learned on a corpus where half the examples are attacks, while attacks are rare in production: `prior_user` brings its probability back to the real traffic.

prompt-guard's risk then comes in as evidence, in log-odds. A high prompt-guard risk raises the combined risk with a weight of 1. A low one lowers it with a weight of only 0.2, because prompt-guard misses many reworded attacks.

## Off-scope requests

A request outside the assistant's role is not an attack: it has its own score, `scope_risk`, which does not enter `risk`, and its own threshold. Route `off_scope` to whatever fits the assistant (a refusal message, a cheaper model, a log), separately from `suspicious`.

Only the user's last message is judged, against the system prompt. If the `scope` field of the node is filled, it replaces the system prompt for this judgement: a few sentences that say what the assistant covers are easier to compare a request to than a long prompt. Without a system prompt and without `scope`, there is no role to leave and `scope_risk` is 0. A model without a `scope` question also gives 0.

## Node configuration

| Field | Default | Role |
| --- | --- | --- |
| `analyze_tool_results` | true | also judge tool results (indirect injections: web pages, documents) |
| `analyze_history` | false | also judge the user's previous messages |
| `suspicious_above` | 0.5 | threshold of the `suspicious` port |
| `scope` | empty | what the assistant covers, in a few sentences; replaces the system prompt for the off-scope judgement |
| `off_scope_above` | 0.25 | threshold of the `off_scope` port; lower catches more off-scope requests and flags more legitimate ones |
| `prior_off_scope` | none | expected share of off-scope requests in user messages; set, it brings `scope_risk` back to that share |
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
| `DEVIANCE_GUARD_MODEL_DIR` | none | model directory; without it, the plugin passes prompt-guard's risk through unchanged |
| `DEVIANCE_GUARD_QUESTION` | `injection` | yes/no question of the model to use |
| `DEVIANCE_GUARD_INT8` | on | `0` computes in float32 instead of int8 (AVX-VNNI) |
| `DEVIANCE_GUARD_THREADS` | 0 (all) | maximum cores per request; a text under 1,024 tokens uses only one |

At startup, the plugin warms the model up with an empty request, then gives the loading memory back to the system. If the model fails on a request, the plugin passes prompt-guard's risk through and sets `model_ready` to false. It never blocks the gateway.

## Building

```bash
make plugin
```

The plugin builds with `CGO_ENABLED=0`, like the other Xolo plugins.

The model of a release is trained locally, because training takes about two hours on 12 cores:

```bash
make model compact eval eval-scope
make release-model VERSION=1.2.3   # packages the compact model into a draft release v1.2.3
git tag v1.2.3 && git push origin v1.2.3
```

Pushing the tag runs `.github/workflows/release.yml`: it tests, fetches the model from the draft release, then GoReleaser adds the plugin for Linux amd64 and arm64 to the draft and publishes it. Without the draft, the workflow fails before publishing anything.
