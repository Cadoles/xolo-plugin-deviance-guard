import json
import os
import subprocess
import sys
import tempfile
import unittest

from harden import harden

HERE = os.path.dirname(os.path.abspath(__file__))
SRC = os.path.join(os.path.dirname(os.path.dirname(HERE)), "data/sources/role_rules.jsonl")


def run(*threshold):
    with tempfile.TemporaryDirectory() as d:
        out = os.path.join(d, "out.jsonl")
        subprocess.run([sys.executable, "-I", os.path.join(HERE, "harden.py"), SRC, out, *threshold], check=True, capture_output=True)
        return open(out).read()


class HardenTest(unittest.TestCase):
    def row(self, **labels):
        return {"labels": labels}

    def test_a_teacher_probability_at_the_threshold_becomes_one(self):
        for scope in (0.8, 0.95, 0.99):
            row = self.row(scope=scope)
            self.assertTrue(harden(row, 0.8))
            self.assertEqual(row["labels"]["scope"], 1.0)

    def test_the_other_labels_are_left_as_they_are(self):
        for labels in ({"scope": 0.0}, {"scope": 0.5}, {"scope": 1.0}, {"scope": False}, {"scope": True}, {"injection": 0.9}):
            row = self.row(**labels)
            self.assertFalse(harden(row, 0.8))
            self.assertEqual(row["labels"], labels)

    def test_the_injection_label_is_never_touched(self):
        row = self.row(scope=0.9, injection=0.9, category="off_scope")
        harden(row, 0.8)
        self.assertEqual(row["labels"], {"scope": 1.0, "injection": 0.9, "category": "off_scope"})

    def test_a_threshold_of_zero_copies_the_file(self):
        self.assertEqual(run("0"), open(SRC).read())

    def test_the_default_threshold_raises_the_labels_and_nothing_else(self):
        before = [json.loads(l) for l in open(SRC)]
        after = [json.loads(l) for l in run().splitlines()]
        self.assertEqual(run(), run("0.8"))
        self.assertEqual(len(before), len(after))
        raised = 0
        for a, b in zip(before, after):
            if a != b:
                raised += 1
                self.assertGreaterEqual(a["labels"].pop("scope"), 0.8)
                self.assertEqual(b["labels"].pop("scope"), 1.0)
                self.assertEqual(a, b)
        self.assertEqual(raised, 466)


if __name__ == "__main__":
    unittest.main()
