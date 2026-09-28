# The model

The detector is an [indecis](../../indecis) model: the multilingual encoder [bekko-embedding-v1-a8m](https://huggingface.co/hotchpotch/bekko-embedding-v1-a8m) (ModernBERT, 4 layers, MIT license), fully fine-tuned with two questions:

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

The `indecis` command is built from the sibling repository `../indecis` (variable `INDECIS_SRC`).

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
| all | 636 | 92.1% | 86.3% | 91.8% | 0.967 |
| SPML, unseen assistants | 210 | 93.8% | 91.0% | 95.8% | 0.986 |
| jackhhao (test) | 180 | 91.7% | 89.4% | 92.7% | 0.978 |
| deepset (test) | 116 | 86.2% | 68.8% | 78.6% | 0.934 |
| unseen WildChat (all benign) | 100 | 97.0% | | | |
| hand-written edge cases | 30 | 90.0% | 92.3% | 85.7% | 0.978 |

The category is right for 88.4% of the 554 labeled references.

On the held-out splits of `build/test` (3,219 examples, mostly templates and SPML), accuracy is 95.8% and AUC 0.992. These splits come from the same sources as the training data, so the references above say more about real traffic.

`make compact` prunes the vocabulary to the 76,047 tokens of the training data and stores the embedding table in int8: the file goes from 289 to 57 MB, for 92.0% accuracy and an AUC of 0.966.

The model this repository replaces (P5, trained in the indecis repository by a dedicated program) got 92.6% and an AUC of 0.972 on the same references. The splits and settings are the same and the templates are identical, yet the two models differ: the cause is not identified yet (order in which the examples are assembled, or a change in the training code since P5). The variance between seeds has not been measured either, so a gap of half a point cannot be told apart from noise.

## Changing the model

- **Changing the policy.** Edit `docs/policy.md`, have the teachers relabel the affected sources (see [data.md](data.md)), review their disagreements, then run `make model`.
- **Adding examples.** Write templates in `model/templates`, or collect real texts and have them labeled. Keep the templates varied: a model quickly learns repeated wordings.
- **Measuring honestly.** Never put the references of `eval/` in the training data, nor in the pruning corpus of `make compact`.
