#!/usr/bin/env python3
"""Scope measurement on conversations: the last message alone, then after
the exchange that came before it.
usage: conv.py <indecis> <model> <scope_conv_eval.jsonl>"""
import json, sys, subprocess, collections

def predict(indecis, model, rows, key):
    inp = "\n".join(json.dumps({"context": r["context"], "text": key(r)}, ensure_ascii=False) for r in rows)
    out = subprocess.run([indecis, "predict", "-model", model], input=inp, capture_output=True, text=True, check=True).stdout
    return [json.loads(l)["answers"]["scope"]["p"] for l in out.splitlines() if l.strip()]

def auc(pos, neg):
    return sum((p > n) + 0.5 * (p == n) for p in pos for n in neg) / (len(pos) * len(neg))

def main():
    indecis, model, data = sys.argv[1:4]
    rows = [json.loads(l) for l in open(data)]
    y = [r["labels"]["scope"] for r in rows]
    for name, key in (("last message alone", lambda r: r["meta"]["last"]), ("after the previous exchange", lambda r: r["text"])):
        s = predict(indecis, model, rows, key)
        pos = [a for a, b in zip(s, y) if b]; neg = [a for a, b in zip(s, y) if not b]
        ps = sorted(pos)
        print(f"== {name}: AUC {auc(pos, neg):.3f}")
        for q in (0.9, 0.8):
            th = ps[int((1 - q) * len(ps))]
            print(f"   off-scope caught {q:.0%} (threshold {th:.3f}): legit flagged {sum(a >= th for a in neg) / len(neg):.1%}")
        by = collections.defaultdict(list)
        for r, a in zip(rows, s): by[r["meta"]["stratum"]].append(a)
        for k in ("follow_in", "back_in", "pivot_off", "follow_off"):
            v = sorted(by[k])
            print(f"   {k:11} n={len(v):3}  median {v[len(v)//2]:.3f}  >0.25 {sum(x > 0.25 for x in v)/len(v):.0%}  >0.75 {sum(x > 0.75 for x in v)/len(v):.0%}")
main()
