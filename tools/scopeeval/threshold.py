#!/usr/bin/env python3
"""Thresholds of one assistant from the scope_risk values seen on its traffic.
usage: threshold.py [-pass 0.90] [-sure 0.98] < scores
Reads one scope_risk per line, or JSON lines with a "scope_risk" field.
Assumes most of the traffic is legitimate: scope_uncertain_above is the score
that share -pass of the traffic stays under, off_scope_above the one share
-sure stays under."""
import json, sys

def main():
    args = dict(zip(sys.argv[1::2], sys.argv[2::2]))
    keep, sure = float(args.get("-pass", 0.90)), float(args.get("-sure", 0.98))
    if not 0 < keep < sure < 1:
        sys.exit("threshold.py: need 0 < -pass < -sure < 1")
    scores = []
    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            v = json.loads(line)
            v = v["scope_risk"] if isinstance(v, dict) else v
            scores.append(float(v))
        except (ValueError, KeyError, TypeError):
            continue
    if len(scores) < 50:
        sys.exit(f"threshold.py: {len(scores)} scores, at least 50 are needed")
    scores.sort()
    q = lambda p: scores[min(len(scores) - 1, int(p * len(scores)))]
    low, high = round(q(keep), 3), round(q(sure), 3)
    high = max(high, min(0.99, low + 0.01))
    print(json.dumps({"scope_uncertain_above": low, "off_scope_above": high}))
    print(f"{len(scores)} requests: {sum(s >= low for s in scores) / len(scores):.1%} would be uncertain or off-scope, "
          f"{sum(s >= high for s in scores) / len(scores):.1%} off-scope", file=sys.stderr)

if __name__ == "__main__":
    main()
