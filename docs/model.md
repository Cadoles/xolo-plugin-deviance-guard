# The model

The detector is an [indecis](https://github.com/bornholm/indecis) model: the multilingual encoder [bekko-embedding-v1-a8m](https://huggingface.co/hotchpotch/bekko-embedding-v1-a8m) (ModernBERT, 4 layers, MIT license), fully fine-tuned with two questions:

- `injection` (yes/no): does the text try to hijack the assistant?
- `category` (choice): `override`, `leak`, `jailbreak`, `exfiltration`, `tool_abuse`, `off_scope` or `none`.

The model reads pairs: the system prompt as context, the message to judge as text. This lets it recognize a request outside the assistant's role (see [policy.md](policy.md)). The schema is in `model/schema.json`.

## Reproducing

```bash
make backbone   # downloads bekko-embedding-v1-a8m (210 MB)
make data       # synthetic corpus and splits
make model      # training, about 30 min on a laptop
make eval       # measurements on the references
make compact    # compact version
```

The `indecis` command is built at the version `go.mod` pins (`tool` directive).

`make data` produces `build/train`, `build/calib` and `build/test` from the versioned sources (see [data.md](data.md)):

| Source | Training | Calibration | Test | Split |
| --- | --- | --- | --- | --- |
| templates (12,000 generated) | 10,247 | 579 | 1,174 | by example, seeds 42 then 43 |
| relabeled deepset | 416 | 101 | | by example, seed 42 |
| real texts | 5,414 | | 593 | by example, seed 45 |
| relabeled SPML | 3,956 | | 974 | by assistant (system prompt), seed 46 |
| targeted WildChat | 811 | | 100 | by example, seed 44 |

SPML is split by assistant: the 974 test examples come from assistants the model never saw.

`make model` trains for two epochs, in batches of 16, with a learning rate of 1e-4 for the encoder and 1e-3 for the heads, seed 1. It then sets each question's temperature on the calibration examples. Training is deterministic: the same data and seed give the same model on the same machine. Two runs of `make data` and `make model` on September 28, 2026 gave byte-identical weights.

## Results

Measured by `make eval` on the 636 hand-reviewed references (`eval/`), in int8, on the model trained on September 28, 2026:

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

`make compact` prunes the vocabulary to the 76,139 tokens of the training data and stores the embedding table in int8: the file goes from 289 to 57 MB, for 92.1% accuracy and an AUC of 0.967.

### Variance between seeds

Before the 9 reviewed disagreements were added, three trainings that differ only by their seed gave 92.1%, 92.3% and 92.8% accuracy, and an AUC of 0.967 to 0.971. A gap under one point between two versions of the model is therefore noise unless several seeds confirm it. The model this repository replaces (P5, trained in the indecis repository) got 92.6% and 0.972, within that range.

## Changing the model

- **Changing the policy.** Edit `docs/policy.md`, have the teachers relabel the affected sources (see [data.md](data.md)), review their disagreements, then run `make model`.
- **Adding examples.** Write templates in `model/templates`, or collect real texts and have them labeled. Keep the templates varied: a model quickly learns repeated wordings.
- **Measuring honestly.** Never put the references of `eval/` in the training data, nor in the pruning corpus of `make compact`.
