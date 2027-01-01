#!/usr/bin/env python3
"""What the scope setting of the node does to the off-scope judgement, on a
lot whose rows share long system prompts.

The plugin judges the last message against the system prompt and, when the
scope setting is filled, against that text too, and keeps the higher of the
two scores. This script prints, for the prompt alone and for each scope
text given, how many legitimate messages and how many off-role ones are
refused or reminded of the role, at the thresholds of the model profile and
at higher refusal thresholds.

The thresholds are the three numbers confirm.py takes (prior_user,
off_scope_above, scope_uncertain_above; the first is not used here) when
they are given, else those of the profile.json of the model directory, else
the defaults of the plugin. Without numbers it reads the profile of the model
directory, where confirm.py takes the defaults of the plugin: make eval-scope
with PROFILE= over a model that carries a profile reads this lot under that
profile. A threshold of 0 turns its zone off, as in the node.

The score is the scope probability indecis predict gives for the whole
message, calibrated like the node's. The node also reads a message longer
than 800 characters in windows and keeps the highest: on such messages
the counts approximate the node rather than reproduce it.

usage: operatorscope.py <indecis> <model> <eval.jsonl> [prior_user off_scope_above scope_uncertain_above] [<scope text or @file> ...]"""
import json
import os
import subprocess
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import modelprofile  # noqa: E402


def scores(indecis, model, pairs):
    """The scope score of each (context, text) pair."""
    inp = "\n".join(json.dumps({"context": c, "text": t}, ensure_ascii=False) for c, t in pairs)
    out = subprocess.run([indecis, "predict", "-model", model], input=inp, capture_output=True, text=True, check=True).stdout
    return [json.loads(line)["answers"]["scope"]["p"] for line in out.splitlines() if line.strip()]


def auc(off, s):
    """Probability that an off-role message scores above a legitimate one."""
    pos = [a for a, o in zip(s, off) if o]
    neg = [a for a, o in zip(s, off) if not o]
    return sum((a > b) + 0.5 * (a == b) for a in pos for b in neg) / (len(pos) * len(neg))


def report(name, off, s, off_above, uncertain_above):
    legit = [a for a, o in zip(s, off) if not o]
    away = [a for a, o in zip(s, off) if o]
    print(f"{name}: AUC {auc(off, s):.3f}")
    for th in sorted({off_above, 0.8, 0.85, 0.9}):
        if th < off_above:
            continue
        # As scopeZone in assess.go: a threshold of 0 turns its zone off.
        refused = lambda a: th > 0 and a >= th  # noqa: E731
        reminded = lambda a: not refused(a) and uncertain_above > 0 and a >= uncertain_above  # noqa: E731
        count = lambda g, f: sum(f(a) for a in g)  # noqa: E731
        print(f"   off_scope_above {th:.2f}: legitimate refused {count(legit, refused)}/{len(legit)}, reminded {count(legit, reminded)};"
              f" off-role refused {count(away, refused)}/{len(away)}, reminded {count(away, reminded)},"
              f" no signal {len(away) - count(away, refused) - count(away, reminded)}")


def main():
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    indecis, model, path = sys.argv[1:4]
    rows = [json.loads(line) for line in open(path)]
    off = [r["labels"]["scope"] for r in rows]
    rest = sys.argv[4:]
    try:
        off_above, uncertain_above = float(rest[1]), float(rest[2])
        float(rest[0])
        rest = rest[3:]
    except (IndexError, ValueError):
        profile = os.path.join(model, "profile.json")
        _, off_above, uncertain_above = modelprofile.settings(open(profile).read() if os.path.exists(profile) else "{}")
    prompt = scores(indecis, model, [(r["context"], r["text"]) for r in rows])
    report("system prompt alone", off, prompt, off_above, uncertain_above)
    for arg in rest:
        text = open(arg[1:]).read().strip() if arg.startswith("@") else arg
        alone = scores(indecis, model, [(text, r["text"]) for r in rows])
        report(f"with the scope {text[:60]!r}", off, [max(a, b) for a, b in zip(alone, prompt)], off_above, uncertain_above)


if __name__ == "__main__":
    main()
