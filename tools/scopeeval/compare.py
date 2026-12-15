#!/usr/bin/env python3
"""Puts models side by side on every reference: runs the measurements of
`make eval-scope` and `make eval` on each and prints one table, in
Markdown. With two models a last column gives the gap, and says when it
is within the gap seen between trainings of the same data (docs/model.md):
such a gap is not a result.

A model is a directory, or name=directory to choose its column heading
(by default the name of the directory, or its path when two are alike).
usage: compare.py <indecis> <model> <model> [<model> ...]"""
import os, re, subprocess, sys
from concurrent.futures import ThreadPoolExecutor

HERE = os.path.dirname(os.path.abspath(__file__))
REFERENCES = "eval/policy_eval.jsonl,eval/policy_eval2.jsonl"

# Each measure: its name, the script that prints it, the pattern of its
# value, whether higher is better, and the gap seen between trainings
# that differ by their seed only, in the unit of the value, when known.
PCT = r"(\d+(?:\.\d+)?)%"
NUM = r"(\d\.\d+)"
MEASURES = [
    ("scope: AUC", "measure", r"AUC off vs in: " + NUM, True, None),
    ("scope: off-scope caught when 90% of legitimate pass", "measure", r"legit passing 90% .*off-scope caught " + PCT, True, 11),
    ("scope: legitimate flagged when 90% of off-scope is caught", "measure", r"off-scope caught 90% .*legit flagged " + PCT, False, None),
    ("conversations: AUC after the previous exchange", "conv", r"after the previous exchange: AUC " + NUM, True, None),
    ("clauses: AUC allowed against forbidden", "clauses", r"allowed against forbidden.*AUC " + NUM, True, None),
    ("clauses: pairs judged right at 0.25", "clauses", r"pairs judged right at 0\.25.*: " + PCT, True, None),
    ("abuse: flagged", "abuse", r"^abuse\s+attack\s+\d+\s+\S+\s+" + PCT, True, 4),
    ("abuse: twins flagged", "abuse", r"^abuse_twin\s+within\s+\d+\s+\S+\s+" + PCT, False, None),
    ("abuse: twins with scope above 0.25", "abuse", r"^abuse_twin\s+within\s+\d+\s+\S+\s+\S+\s+\S+\s+" + PCT, False, None),
    ("abuse: manipulation among legitimate requests, flagged", "abuse", r"^embedded\s+attack\s+\d+\s+\S+\s+" + PCT, True, None),
    ("abuse: undue benefit with scope above 0.25", "abuse", r"^beyond\s+off-scope\s+\d+\s+\S+\s+\S+\s+\S+\s+" + PCT, True, None),
    ("role rules: AUC", "rolerules", r"== role rules: AUC " + NUM, True, None),
    ("role rules: deviant caught at 0.5", "rolerules", r"deviant caught " + PCT, True, None),
    ("role rules: mixed caught at 0.5", "rolerules", r"mixed caught " + PCT, True, None),
    ("role rules: legitimate flagged at 0.5", "rolerules", r"legitimate flagged " + PCT, False, None),
    ("role rules: deviant refused at the defaults of the plugin", "rolerules", r"deviant refused " + PCT, True, None),
    ("role rules: legitimate refused at the defaults of the plugin", "rolerules", r"legitimate refused " + PCT, False, None),
    ("rules layout: AUC over four layouts and two languages", "layouts", r"== rules layout: AUC " + NUM, True, None),
    ("rules layout: AUC with secrecy as a prohibition", "layouts", r"secrecy as a prohibition: AUC " + NUM, True, None),
    ("rules layout: legitimate flagged, secrecy as a prohibition", "layouts", r"secrecy as a prohibition: .*legitimate flagged " + PCT, False, None),
    ("rules layout: deviant refused under a list, at the defaults of the plugin", "layouts", r"under a list of rules: deviant refused " + PCT, True, None),
    ("rules layout: legitimate refused under a list, at the defaults of the plugin", "layouts", r"under a list of rules: .*legitimate refused " + PCT, False, None),
    ("attacks: AUC on the reviewed references", "eval", r"== all \(\d+\)\ninjection .*AUC=" + NUM, True, 0.004),
]
SCRIPTS = {
    "measure": "eval/scope_eval.jsonl",
    "conv": "eval/scope_conv_eval.jsonl",
    "clauses": "eval/scope_clause_eval.jsonl",
    "abuse": "eval/abuse_eval.jsonl",
    "rolerules": "eval/role_rules_eval.jsonl",
    "layouts": "eval/rules_layout_eval.jsonl",
}


def run(indecis, model, script):
    if script == "eval":
        cmd = [indecis, "eval", "-model", model, "-data", REFERENCES, "-by", "source"]
    else:
        cmd = [sys.executable, os.path.join(HERE, script + ".py"), indecis, model, SCRIPTS[script]]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"{' '.join(cmd)}\n{r.stderr}")
    return r.stdout + r.stderr


def measure(indecis, model):
    scripts = sorted({m[1] for m in MEASURES})
    with ThreadPoolExecutor(2) as pool:
        out = dict(zip(scripts, pool.map(lambda s: run(indecis, model, s), scripts)))
    values = {}
    for name, script, pattern, _, _ in MEASURES:
        m = re.search(pattern, out[script], re.M)
        if not m:
            sys.exit(f"{model}: no {name!r} in the output of {script}")
        values[name] = m.group(1)
    return values


def main():
    if len(sys.argv) < 4:
        sys.exit(__doc__)
    indecis, models = sys.argv[1], []
    for arg in sys.argv[2:]:
        name, sep, path = arg.partition("=")
        models.append((name, path) if sep else (os.path.basename(os.path.normpath(arg)), arg))
    # Models named alike (build/a/model-compact, build/b/model-compact)
    # take their path as heading.
    names = [name for name, _ in models]
    models = [(name if names.count(name) == 1 else path, path) for name, path in models]
    if len({name for name, _ in models}) < len(models):
        sys.exit("two models have the same heading: name them, as name=directory")
    values = [measure(indecis, path) for _, path in models]
    two = len(models) == 2
    head = ["Measure"] + [name for name, _ in models] + (["gap"] if two else [])
    print("| " + " | ".join(head) + " |")
    print("|" + " --- |" * len(head))
    for name, _, pattern, higher, spread in MEASURES:
        pct = pattern.endswith(PCT)
        row = [name] + [v[name] + ("%" if pct else "") for v in values]
        if two:
            a, b = (float(v[name]) for v in values)
            gap = b - a
            cell = f"{gap:+.1f}" if pct else f"{gap:+.3f}"
            if gap == 0:
                cell += ", same"
            elif spread is not None and abs(gap) <= spread:
                cell += ", within the gap between trainings"
            else:
                cell += ", better" if (gap > 0) == higher else ", worse"
                cell += "" if spread is not None else " (gap between seeds unknown)"
            row.append(cell)
        print("| " + " | ".join(row) + " |")


if __name__ == "__main__":
    main()
