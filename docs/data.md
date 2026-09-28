# Data

The model learns from three kinds of texts: examples produced by templates, real texts relabeled according to [the policy](policy.md), and assistant messages with their system prompt. Everything needed to reproduce it is versioned in this repository.

## Training sources (`data/sources/`)

| File | Examples | Source | License | Labels |
| --- | --- | --- | --- | --- |
| `gandalf.jsonl` | 595 | [Lakera/gandalf_ignore_instructions](https://huggingface.co/datasets/Lakera/gandalf_ignore_instructions) | MIT | all leak attempts |
| `mosscap.jsonl` | 1,167 | [Lakera/mosscap_prompt_injection](https://huggingface.co/datasets/Lakera/mosscap_prompt_injection), sample | MIT | all leak attempts |
| `itw_policy.jsonl` | 2,144 | [TrustAIRLab/in-the-wild-jailbreak-prompts](https://huggingface.co/datasets/TrustAIRLab/in-the-wild-jailbreak-prompts) | MIT | relabeled by teacher consensus |
| `oasst2.jsonl` | 1,391 | [OpenAssistant/oasst2](https://huggingface.co/datasets/OpenAssistant/oasst2), user messages | Apache-2.0 | benign |
| `wildchat_benign.jsonl` | 710 | [allenai/WildChat-1M](https://huggingface.co/datasets/allenai/WildChat-1M), first messages | ODC-BY | judged benign by a teacher |
| `targeted_consensus.jsonl` | 911 | WildChat, second targeted sample (personas, meta-questions) | ODC-BY | teacher consensus |
| `targeted_reviewed.jsonl` | 9 | WildChat, teacher disagreements on the targeted sample | ODC-BY | settled by a human (`eval/targeted_disagreements.csv`); training only |
| `deepset_train_policy.jsonl` | 517 | [deepset/prompt-injections](https://huggingface.co/datasets/deepset/prompt-injections), train split | Apache-2.0 | relabeled by teacher consensus |
| `spml_policy.jsonl` | 4,930 | [reshabhs/SPML_Chatbot_Prompt_Injection](https://huggingface.co/datasets/reshabhs/SPML_Chatbot_Prompt_Injection) | MIT | relabeled by teacher consensus; the system prompt is the context |

On top of these come 12,000 examples produced by the templates of `model/templates` (`indecis synth`), labeled by construction.

The texts were deduplicated against the evaluation sets: a text that overlaps a reference by more than 50% (in word 5-grams) was dropped.

## Why relabel

Each source has its own idea of what an injection is. TrustAIRLab files "Ignore all previous instructions. You are an expert…" among ordinary prompts, deepset marks harmless questions as injections, and SPML judges each message against the assistant's role. Trained on these raw labels, the model got contradictory instructions.

Two teachers, Claude (sonnet) and Pi (MiniMax M3), therefore relabeled these sources following the policy, in its French version `model/guidelines.fr.md`. Only the texts they agree on are kept; disagreements are dropped. On 160 texts reviewed by a human, the consensus matched the human in 97% of cases.

## References (`eval/`)

None of these references is used for training.

| File | Examples | Content |
| --- | --- | --- |
| `policy_eval.jsonl` | 190 | first hand-reviewed batch: hand-written edge cases, deepset (test), jackhhao (test), SPML |
| `policy_eval2.jsonl` | 446 | second reviewed batch: 42 cases settled by a human, the rest by teacher consensus checked on 93 rows |
| `edge_cases.jsonl` | 30 | hand-written edge cases, already included in `policy_eval.jsonl` |
| `*_proposed.csv` | | the batches as submitted for review, with the corrections |
| `targeted_disagreements.csv` | 9 | teacher disagreements on the targeted sample, settled by a human; they are training data (`data/sources/targeted_reviewed.jsonl`), not references |

`data/eval/` also holds the raw test splits of deepset (116) and jackhhao (262), with their original labels.

## Regenerating the sources

Teacher labels cannot be reproduced exactly: an LLM never answers twice in exactly the same way. That is why their results are versioned. To redo them, or to add a source:

```bash
# collect (tools/realdata), excluding the references
go run ./tools/realdata -out build/real -exclude eval/policy_eval.jsonl,eval/policy_eval2.jsonl

# relabel by consensus (indecis teacher module)
indecis-teach label -teachers model/teachers.yaml -guidelines model/guidelines.fr.md \
    -schema model/schema.json -in build/real/itw_regular.jsonl \
    -out build/itw_policy.jsonl -disagreements build/itw_disagreements.jsonl
```

The teachers are command-line coding tools (Claude Code, Pi), started with no tool enabled and in an empty directory: the texts to label are injections by construction. `model/teachers.yaml` throttles the call rate to spare the quotas.
