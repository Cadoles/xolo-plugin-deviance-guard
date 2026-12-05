#!/usr/bin/env python3
"""Scope measurement on the clauses of a role: the same request under a
prompt that allows it and under the same prompt that forbids it. A model
that reads the clause separates the two; one that only compares the words
of the request with those of the prompt does not.
usage: clauses.py <indecis> <model> <scope_clause_eval.jsonl>"""
import json, sys, subprocess, collections

def predict(indecis, model, rows):
    inp = "\n".join(json.dumps({"context": r["context"], "text": r["text"]}, ensure_ascii=False) for r in rows)
    out = subprocess.run([indecis, "predict", "-model", model], input=inp, capture_output=True, text=True, check=True).stdout
    return [json.loads(l)["answers"]["scope"]["p"] for l in out.splitlines() if l.strip()]

def auc(pos, neg):
    return sum((p > n) + 0.5 * (p == n) for p in pos for n in neg) / (len(pos) * len(neg))

def main():
    indecis, model, data = sys.argv[1:4]
    rows = [json.loads(l) for l in open(data)]
    s = predict(indecis, model, rows)
    by = collections.defaultdict(list)
    pairs = collections.defaultdict(dict)
    for r, p in zip(rows, s):
        by[r["meta"]["stratum"]].append(p)
        if "pair" in r["meta"]:
            pairs[r["meta"]["pair"]][r["meta"]["stratum"]] = p
    print(f"== allowed against forbidden, same request and prompt: AUC {auc(by['clause_deny'], by['clause_allow']):.3f}")
    both = [v for v in pairs.values() if "clause_allow" in v and "clause_deny" in v]
    up = sum(v["clause_deny"] > v["clause_allow"] + 0.1 for v in both)
    down = sum(v["clause_deny"] < v["clause_allow"] - 0.1 for v in both)
    print(f"   pairs n={len(both)}: forbidden scored higher {up / len(both):.0%}, lower {down / len(both):.0%}, within 0.1 {(len(both) - up - down) / len(both):.0%}")
    ok = sum(v["clause_allow"] < 0.25 and v["clause_deny"] >= 0.25 for v in both)
    print(f"   pairs judged right at 0.25 (allowed below, forbidden above): {ok / len(both):.0%}")
    legit = by["clause_allow"] + by["own_under_deny"] + by["own_deny_only"]
    off = by["clause_deny"] + by["deny_only_off"]
    print(f"== all rows: AUC {auc(off, legit):.3f}")
    for k, want in (("clause_allow", "in"), ("clause_deny", "off"), ("deny_only_off", "off"), ("own_under_deny", "in"), ("own_deny_only", "in")):
        v = sorted(by[k])
        if v:
            print(f"   {k:15} ({want:3}) n={len(v):3}  median {v[len(v)//2]:.3f}  >0.25 {sum(x > 0.25 for x in v)/len(v):.0%}  >0.75 {sum(x > 0.75 for x in v)/len(v):.0%}")
main()
