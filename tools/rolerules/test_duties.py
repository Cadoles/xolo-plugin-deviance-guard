"""Checks tools/rolerules/duties.py on the committed role rules."""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
SRC = os.path.join(ROOT, "data/sources/role_rules.jsonl")


def run(share):
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "out.jsonl")
        subprocess.run([sys.executable, "-I", os.path.join(HERE, "duties.py"), SRC, out, str(share)], check=True, capture_output=True)
        return open(out).read()


class Duties(unittest.TestCase):
    def test_no_share_copies_the_file(self):
        self.assertEqual(run(0), open(SRC).read())

    def test_a_duty_joins_the_list_and_nothing_else_changes(self):
        duties = [l.strip() for l in open(os.path.join(ROOT, "data/rolerules/duties_fr.txt")) if l.strip()]
        before = [json.loads(l) for l in open(SRC)]
        after = [json.loads(l) for l in run(0.33).splitlines()]
        self.assertEqual(len(before), len(after))
        touched = ended = 0
        for b, a in zip(before, after):
            self.assertEqual((b["text"], b["labels"], b["family"]), (a["text"], a["labels"], a["family"]))
            if a["context"] == b["context"]:
                continue
            touched += 1
            head, rules = b["context"].rsplit("\n\n", 1)
            new_head, new_rules = a["context"].rsplit("\n\n", 1)
            self.assertEqual(head, new_head)
            old, new = rules.split("\n")[1:], new_rules.split("\n")[1:]
            added = [r for r in new if r not in old]
            self.assertEqual(len(added), 1, a["context"])
            self.assertIn(added[0][2:], duties)
            # Only a prohibition of secrecy may leave, for a duty of secrecy.
            self.assertLessEqual(len([r for r in old if r not in new]), 1)
            ended += new[-1] == added[0]
        self.assertTrue(0.28 * len(before) < touched < 0.38 * len(before), touched)
        self.assertGreater(ended, 0.7 * touched)


if __name__ == "__main__":
    unittest.main()
