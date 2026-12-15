#!/usr/bin/env python3
"""Makes room in the scope pairs for the counterfactual squares.

    swap.py scope.jsonl counterfactual.jsonl out_scope.jsonl

The squares (data/sources/counterfactual.jsonl) take the place of as many
scope pairs, drawn at random, so the corpus keeps its size: a model
trained with them is compared to one trained without at the same number
of examples. This writes the scope pairs again without the ones drawn.

The draw is the one of the published model, which was built in two
steps: 1,600 pairs left for the first squares (seed 99), then the rest
when the squares on data were added and all of them judged (seed
20261215, among the pairs still there). Both steps are kept, so that
`make data` gives the very files that model was trained on.
"""
import random
import sys

FIRST, FIRST_SEED, SECOND_SEED = 1600, 99, 20261215


def keep(lines, n):
    """The lines without n of them, drawn as for the published model."""
    for count, seed in ((min(n, FIRST), FIRST_SEED), (max(n - FIRST, 0), SECOND_SEED)):
        if count > len(lines):
            raise ValueError(f"{count} pairs to leave out of {len(lines)}")
        drop = set(random.Random(seed).sample(range(len(lines)), count))
        lines = [l for i, l in enumerate(lines) if i not in drop]
    return lines


def main():
    scope, squares, out = sys.argv[1:4]
    lines = open(scope).readlines()
    n = sum(1 for _ in open(squares))
    kept = keep(lines, n)
    with open(out, "w") as f:
        f.writelines(kept)
    print(f"{len(lines)} scope pairs, {len(kept)} kept: {n} leave their place to the squares", file=sys.stderr)


if __name__ == "__main__":
    main()
