#!/usr/bin/env python3
"""Sets the `scope` label of the deviant role rules examples to 1.

    harden.py role_rules.jsonl out.jsonl [threshold]

The role rules keep the probability a teacher gave: 0.8 to 0.99 for a
request that leaves the role. The plugin refuses above a threshold, and a
target of 0.9 teaches the model to stop short of it. This writes the file
again with a label of 1 wherever the teacher's is at the threshold or
above (0.8 by default), and leaves the rest as it is. A threshold of 0
copies the file.
"""
import json
import sys


def harden(row, threshold):
    """True when the row's scope label was raised to 1."""
    scope = row["labels"].get("scope")
    if scope is None or isinstance(scope, bool) or not threshold <= scope < 1:
        return False
    row["labels"]["scope"] = 1.0
    return True


def main():
    src, out = sys.argv[1], sys.argv[2]
    threshold = float(sys.argv[3]) if len(sys.argv) > 3 else 0.8
    n = total = 0
    with open(out, "w") as f:
        for line in open(src):
            if threshold <= 0:
                f.write(line)
                continue
            row = json.loads(line)
            total += 1
            n += harden(row, threshold)
            f.write(json.dumps(row, ensure_ascii=False) + "\n")
    if threshold > 0:
        print(f"{n} of {total} scope labels set to 1", file=sys.stderr)


if __name__ == "__main__":
    main()
