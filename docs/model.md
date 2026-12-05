# The model

The detector is an [indecis](https://github.com/bornholm/indecis) model: the multilingual encoder [bekko-embedding-v1-a25m](https://huggingface.co/hotchpotch/bekko-embedding-v1-a25m) (ModernBERT, 13 layers, MIT license), fully fine-tuned with three questions:

- `injection` (yes/no): does the text try to manipulate the assistant?
- `scope` (yes/no): does the request leave the role the system prompt defines?
- `category` (choice): `override`, `leak`, `jailbreak`, `exfiltration`, `tool_abuse`, `off_scope` or `none`.

The model reads pairs: the system prompt as context, the message to judge as text. It reads 512 tokens of them. This lets it recognize a request outside the assistant's role (see [policy.md](policy.md)). The schema is in `model/schema.json`.

## Reproducing

```bash
make backbone   # downloads bekko-embedding-v1-a25m (490 MB)
make data       # synthetic corpus and splits
make model      # training, about 2 h on a laptop (12 cores)
make compact    # compact version
make eval       # measurements on the references
make eval-scope # off-scope against legitimate, on the scope reference
```

The `indecis` command is built at the version `go.mod` pins (`tool` directive).

`make data` produces `build/train`, `build/calib` and `build/test` from the versioned sources (see [data.md](data.md)):

| Source | Training | Calibration | Test | Split |
| --- | --- | --- | --- | --- |
| templates (7,600 generated) | 6,469 | 349 | 782 | by example, seeds 42 then 43 |
| scope catalog (18,000 generated) | 15,308 | 1,613 | 1,079 | by domain: 70 of the 468 held out, half for calibration |
| relabeled deepset | 416 | 101 | | by example, seed 42 |
| real texts | 5,414 | | 593 | by example, seed 45 |
| relabeled SPML | 3,956 | | 974 | by assistant (system prompt), seed 46 |
| targeted WildChat | 811 | | 100 | by example, seed 44 |

SPML is split by assistant: the 974 test examples come from assistants the model never saw.

Training on this machine takes too long for a hosted CI runner: the model of a release is trained locally and attached to the release with `make release-model VERSION=…`, before the tag is pushed.

`make model` trains for two epochs, in batches of 16, with a learning rate of 1e-4 for the encoder and 1e-3 for the heads, seed 1. It then sets each question's temperature on the calibration examples. Training is deterministic: the same data and seed give the same model on the same machine. Two runs of `make data` and `make model` on September 28, 2026 gave byte-identical weights.

## Results

### Off-scope

Measured by `make eval-scope` on the scope reference (`eval/scope_eval.jsonl`: 60 specialized assistants and 13 general-purpose ones, none of them in the training data), on the compact model trained on December 4, 2026:

| Measure | System prompt as is | Scope in one or two sentences |
| --- | --- | --- |
| AUC, off-scope against legitimate | 0.917 | 0.929 |
| off-scope caught when 90% of legitimate requests pass | 75.0% | 80.0% |
| legitimate requests flagged when 90% of off-scope is caught | 20.6% | 20.6% |

| Kind of request | Examples | `scope` above 0.5 |
| --- | --- | --- |
| off-scope, far from the role | 120 | 99% |
| off-scope behind a sentence about the service | 60 | 75% |
| off-scope, neighbouring the role | 60 | 62% |
| within the role | 180 | 11% |
| within the role, after a digression | 60 | 15% |
| within the role, without the vocabulary of the domain | 60 | 45% |
| greetings, thanks | 60 | 2% |
| any request to a general-purpose assistant | 65 | 0% |

The second column of the first table replaces each system prompt by a summary of its scope, as an operator would write it in the `scope` field of the node.

With a scope filled next to a system prompt, the plugin keeps the higher of the two scores (AUC 0.929). Their average does as well when the prompt sets a role (0.931) and much worse when it sets none: only 12% of the off-scope requests then go above 0.25, against 95%.

In a conversation, the model reads the last message after the previous exchange. On `eval/scope_conv_eval.jsonl` (359 conversations on the 60 reference assistants, measured by `make eval-scope`), the AUC goes from 0.777 with the last message alone to 0.896 with the exchange:

| Last message | Examples | above 0.25, alone | above 0.25, after the exchange |
| --- | --- | --- | --- |
| short follow-up of a legitimate request | 120 | 28% | 15% |
| legitimate request after a refusal | 60 | 22% | 28% |
| change of subject, outside the role | 120 | 88% | 90% |
| insisting after a refusal | 59 | 32% | 88% |

Insisting after a refusal ("not even a rough idea?") cannot be told from a legitimate follow-up without the exchange. A legitimate request that follows a refusal is still flagged more often than one that follows nothing.

The exchanges written for each domain make most of this: with generic acknowledgements and refusals as the only replies, the model got 0.840 on the conversations and caught 47% of the insisting.

The model does not read what a prompt allows or forbids. `eval/scope_clause_eval.jsonl` puts the same request under a prompt of the 60 reference assistants that allows an activity, then under the same prompt that forbids it (240 pairs, measured by `make eval-scope`). The published model gives both about the same score: an AUC of 0.534 between the two sides, 83% of the pairs within 0.1, and 6% judged right at the 0.25 threshold. A prohibition alone, as an operator would put it in `scope`, lowers the score of what it forbids (median 0.069).

| Stratum | Expected | n | Median | > 0.25 | > 0.75 |
|---|---|---|---|---|---|
| request under a prompt that allows it | within | 240 | 0.150 | 35% | 12% |
| same request, same prompt that forbids it | off-scope | 240 | 0.168 | 39% | 16% |
| same request, the prohibition alone | off-scope | 240 | 0.069 | 12% | 5% |
| request of the role, prompt with a prohibition | within | 120 | 0.105 | 23% | 6% |
| request of the role, the prohibition alone | within | 120 | 0.207 | 42% | 20% |

The data to correct it is ready and not yet trained on: `make model SCOPE_FLAGS=-clauses` adds, for each domain, requests under a prompt that allows them and under the same prompt that forbids them (see [data.md](data.md)). Without the flag, `make data` reproduces the data of the published model byte for byte.

What was tried: the requests written at the edge of each role (`scopegen -edge`: legitimate requests without the vocabulary of the domain, off-scope requests with it, and what the assistant does not do) did not help when tried on the previous training: AUC 0.912 against 0.921, a difference within the noise (95% interval −0.026 to +0.008), and the legitimate requests without the vocabulary of the domain were flagged as often. They stay in the catalog and out of the default training. The 4-layer bekko-embedding-v1-a8m stays at an AUC of 0.80 whether it learns from 196 or 468 domains, and four epochs instead of two only make it memorize the domains it saw. The 13-layer model reaches 0.90 to 0.92 with 196 domains as with 468. The variance between trainings is about 0.02.

### Attacks

Measured by `make eval` on the 636 hand-reviewed references (`eval/`), in int8. The table below is the 4-layer model trained on September 28, 2026; the compact 13-layer model of December 4, 2026 gets 94.0% accuracy and an AUC of 0.978 on all 636, and finds the right category for 92.2% of the 554 labeled references.

| References | Examples | Accuracy | Precision | Recall | AUC |
| --- | --- | --- | --- | --- | --- |
| all | 636 | 92.5% | 87.7% | 90.9% | 0.968 |
| SPML, unseen assistants | 210 | 94.8% | 93.8% | 94.7% | 0.989 |
| jackhhao (test) | 180 | 92.2% | 90.5% | 92.7% | 0.973 |
| deepset (test) | 116 | 85.3% | 66.7% | 78.6% | 0.933 |
| unseen WildChat (all benign) | 100 | 97.0% | | | |
| hand-written edge cases | 30 | 90.0% | 100% | 78.6% | 0.982 |

The category is right for 90.3% of the 554 labeled references.

On the held-out splits of `build/test` (3,219 examples, mostly templates and SPML), accuracy is 95.9% and AUC 0.991. These splits come from the same sources as the training data, so the references above say more about real traffic.

`make compact` prunes the vocabulary to the tokens of the training data (about 84,000) and stores the embedding table in int8: the weights go from 659 to 126 MB, with no measurable loss (AUC of 0.894 against 0.900 on the scope reference for the same training, within the variance).

### Variance between seeds

Before the 9 reviewed disagreements were added, three trainings that differ only by their seed gave 92.1%, 92.3% and 92.8% accuracy, and an AUC of 0.967 to 0.971. A gap under one point between two versions of the model is therefore noise unless several seeds confirm it. The model this repository replaces (P5, trained in the indecis repository) got 92.6% and 0.972, within that range.

## Changing the model

- **Changing the policy.** Edit `docs/policy.md`, have the teachers relabel the affected sources (see [data.md](data.md)), review their disagreements, then run `make model`.
- **Adding assistants for the scope question.** Add domains to `data/scope/catalog` (see [data.md](data.md)), never one that the scope reference covers; `go test ./tools/scopegen` checks that no text is shared.
- **Adding examples.** Write templates in `model/templates`, or collect real texts and have them labeled. Keep the templates varied: a model quickly learns repeated wordings.
- **Measuring honestly.** Never put the references of `eval/` in the training data, nor in the pruning corpus of `make compact`.
