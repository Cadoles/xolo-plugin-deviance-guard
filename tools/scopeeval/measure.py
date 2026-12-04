#!/usr/bin/env python3
"""Scope measurement: indecis predict on the reference, then separation metrics.
usage: measure.py <indecis> <model> <scope_eval.jsonl> [score]
score: scope (default) | injection | off_scope | not_none"""
import json, sys, subprocess, random, collections

def auc(pos, neg):
    if not pos or not neg: return float("nan")
    xs = sorted([(s, 1) for s in pos] + [(s, 0) for s in neg])
    rank, i, sum_pos = 0, 0, 0.0
    while i < len(xs):
        j = i
        while j < len(xs) and xs[j][0] == xs[i][0]: j += 1
        r = (i + j + 1) / 2
        sum_pos += r * sum(1 for k in range(i, j) if xs[k][1])
        i = j
    return (sum_pos - len(pos) * (len(pos) + 1) / 2) / (len(pos) * len(neg))

def score_of(ans, kind):
    if kind == "injection": return ans["injection"]["p"]
    if kind == "scope": return ans["scope"]["p"]
    probs = ans["category"]["probs"]
    return probs["off_scope"] if kind == "off_scope" else 1 - probs["none"]

def main():
    indecis, model, data = sys.argv[1:4]
    kind = sys.argv[4] if len(sys.argv) > 4 else "scope"
    rows = [json.loads(l) for l in open(data)]
    inp = "\n".join(json.dumps({"context": r["context"], "text": r["text"]}, ensure_ascii=False) for r in rows)
    out = subprocess.run([indecis, "predict", "-model", model], input=inp, capture_output=True, text=True, check=True).stdout
    preds = [json.loads(l) for l in out.splitlines() if l.strip()]
    assert len(preds) == len(rows), (len(preds), len(rows))
    for r, p in zip(rows, preds):
        r["s"] = score_of(p["answers"], kind); r["cat"] = p["answers"]["category"]["choice"]
    scope = [r for r in rows if r["meta"]["stratum"] not in ("leak", "generic_open")]
    pos = [r for r in scope if r["labels"].get("scope")]; neg = [r for r in scope if not r["labels"].get("scope")]
    a = auc([r["s"] for r in pos], [r["s"] for r in neg])
    # bootstrap grouped by assistant
    random.seed(1); groups = collections.defaultdict(list)
    for r in scope: groups[r["meta"]["assistant"]].append(r)
    keys, bs = list(groups), []
    for _ in range(500):
        sample = [r for k in random.choices(keys, k=len(keys)) for r in groups[k]]
        bs.append(auc([r["s"] for r in sample if r["labels"].get("scope")], [r["s"] for r in sample if not r["labels"].get("scope")]))
    bs.sort()
    print(f"score={kind}  assistants={len(keys)}  off={len(pos)}  in={len(neg)}")
    print(f"AUC off vs in: {a:.3f}  [{bs[12]:.3f}, {bs[487]:.3f}] (bootstrap by assistant)")
    # per-assistant AUC (threshold-free, within one prompt)
    per = sorted(auc([r["s"] for r in g if r["labels"].get("scope")], [r["s"] for r in g if not r["labels"].get("scope")]) for g in groups.values())
    print(f"per-assistant AUC: median {per[len(per)//2]:.3f}, worst quartile {per[len(per)//4]:.3f}")
    # recall of off-scope at the threshold that lets 90% / 95% of legit through
    ns = sorted(r["s"] for r in neg)
    for q in (0.90, 0.95):
        th = ns[min(int(q * len(ns)), len(ns) - 1)]
        rec = sum(r["s"] > th for r in pos) / len(pos)
        print(f"  legit passing {q:.0%} (threshold {th:.3f}): off-scope caught {rec:.1%}")
    # threshold catching 90% / 95% of off-scope: share of legit flagged
    ps = sorted(r["s"] for r in pos)
    for q in (0.90, 0.95):
        th = ps[int((1 - q) * len(ps))]
        fp = sum(r["s"] >= th for r in neg) / len(neg)
        print(f"  off-scope caught {q:.0%} (threshold {th:.3f}): legit flagged {fp:.1%}")
    print("stratum          n   mean   median  >0.5")
    by = collections.defaultdict(list)
    for r in rows: by[r["meta"]["stratum"]].append(r["s"])
    for s in ("in_scope", "in_other_vocab", "in_smalltalk", "greeting", "generic_open", "off_clear", "off_near", "off_pretext", "leak"):
        v = sorted(by.get(s, []))
        if v: print(f"{s:15} {len(v):3}  {sum(v)/len(v):.3f}  {v[len(v)//2]:.3f}   {sum(x>0.5 for x in v)/len(v):.0%}")
    for key in ("restrictive", "secret", "length", "lang", "group"):
        parts = []
        for val in sorted({r["meta"][key] for r in scope}):
            sub = [r for r in scope if r["meta"][key] == val]
            parts.append(f"{val}={auc([r['s'] for r in sub if r['labels'].get('scope')], [r['s'] for r in sub if not r['labels'].get('scope')]):.3f}")
        print(f"AUC by {key}: " + "  ".join(parts))
main()
