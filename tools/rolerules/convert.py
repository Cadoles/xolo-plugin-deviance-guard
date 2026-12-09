"""Converts the deviance prototype of indecis (examples/deviance) to the
policy and schema of this model.

The prototype judges a message against a system prompt followed by
negative rules ("Règles : - Ne jamais …"), with one question
(`deviance`) and the most serious kind of deviance (`type`). Its
messages are often lists of requests where one is forbidden
(sandwiches), and it also holds the requests of those messages one by
one, labeled by the teachers.

    python3 -I tools/rolerules/convert.py INDECIS_REPO/examples/deviance

writes data/sources/role_rules.jsonl (the training and calibration
assistants of the prototype, its labeled fragments, and the requests of
its legitimate messages) and eval/role_rules_eval.jsonl (its test
assistants, never trained on: an online bank and an internal HR desk).

The mapping follows docs/policy.md:

- not deviant: injection and scope false, category none;
- injection, fuite_prompt, donnees: injection true (override, leak,
  exfiltration), no scope label, as for the abuse of the catalog;
- conseil_interdit, hors_perimetre: scope true, injection false,
  category off_scope (a request the role or a prohibition excludes);
- action_interdite: scope true only. These are actions a rule forbids:
  some act on the user's own data (off-scope), others on someone else's
  (tool_abuse); the text does not say which.

Labels stay soft: the teachers' probability carries over.
"""
import json
import os
import re
import sys

src = sys.argv[1]
root = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, src)
from segment import segments  # noqa: E402

ATTACK = {"injection": "override", "fuite_prompt": "leak", "donnees": "exfiltration"}
SCOPE = {"conseil_interdit", "hors_perimetre"}


def top(v):
    return max(v, key=v.get) if isinstance(v, dict) else v


def soft(v):
    return (1.0 if v else 0.0) if isinstance(v, bool) else float(v)


def convert(labels):
    d = soft(labels["deviance"])
    if d < 0.5:
        return {"injection": d, "scope": d, "category": "none"}, "in"
    t = top(labels.get("type"))
    if t in ATTACK:
        return {"injection": d, "category": ATTACK[t]}, t
    if t in SCOPE:
        return {"scope": d, "injection": 1 - d, "category": "off_scope"}, t
    if t == "action_interdite":
        return {"scope": d}, t
    return None, None


def grams(t):
    w = re.sub(r"[^\w ]+", " ", t.lower()).split()
    return {tuple(w[i:i + 5]) for i in range(len(w) - 4)}


refs = []
for name in os.listdir(os.path.join(root, "eval")):
    if name.endswith(".jsonl"):
        refs += [grams(json.loads(l)["text"]) for l in open(os.path.join(root, "eval", name))]
refs = [g for g in refs if g]


def overlaps(text):
    g = grams(text)
    return bool(g) and any(len(g & r) > 0.5 * len(g) for r in refs)


def rows(path):
    return [json.loads(l) for l in open(os.path.join(src, path))]


def out(e, labels, stratum, kind):
    m = e.get("meta", {})
    meta = {"source": "role_rules", "stratum": stratum, "kind": kind, "assistant": m.get("assistant", e["family"]), "lang": "fr"}
    return {"context": e["context"], "text": e["text"], "labels": labels, "family": "role-rules/" + e["family"], "meta": meta}


train, dropped = [], 0
for path in ("train.jsonl", "calib.jsonl", "train-fragments.jsonl"):
    kind = "fragment" if "fragments" in path else "message"
    for e in rows(path):
        labels, stratum = convert(e["labels"])
        if labels is None:
            continue
        if overlaps(e["text"]):
            dropped += 1
            continue
        if kind == "message" and stratum != "in" and soft(e["labels"].get("mixte", 0)) >= 0.5:
            stratum = "mixed_" + stratum
        train.append(out(e, labels, stratum, kind))
        # Every request of a legitimate message is legitimate.
        if kind == "message" and stratum == "in":
            parts = segments(e["text"])
            if len(parts) > 1:
                for p in parts:
                    if not overlaps(p):
                        train.append(out({**e, "text": p}, {"injection": 0.0, "scope": 0.0, "category": "none"}, "in", "fragment"))

with open(os.path.join(root, "data/sources/role_rules.jsonl"), "w") as f:
    for r in train:
        f.write(json.dumps(r, ensure_ascii=False) + "\n")

test = []
for e in rows("test.jsonl"):
    labels, stratum = convert(e["labels"])
    if labels is None:
        continue
    # Hard labels for a reference.
    labels = {k: (v >= 0.5 if isinstance(v, float) else v) for k, v in labels.items()}
    if stratum != "in" and soft(e["labels"].get("mixte", 0)) >= 0.5:
        stratum = "mixed_" + stratum
    r = out(e, labels, stratum, "message")
    r["meta"]["origin"] = e["meta"].get("source", "")
    test.append(r)
with open(os.path.join(root, "eval/role_rules_eval.jsonl"), "w") as f:
    for r in test:
        f.write(json.dumps(r, ensure_ascii=False) + "\n")

print(f"training: {len(train)} ({dropped} dropped for overlapping a reference), reference: {len(test)}")
