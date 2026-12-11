"""convert.py run on a fresh copy, without the reference it writes,
gives the committed files.

    python3 -I -m unittest discover -s tools/rolerules
"""
import os
import shutil
import subprocess
import sys
import tempfile
import unittest

here = os.path.dirname(os.path.abspath(__file__))
root = os.path.dirname(os.path.dirname(here))
OUTPUTS = ("data/sources/role_rules.jsonl", "eval/role_rules_eval.jsonl")


class ConvertTest(unittest.TestCase):
    def test_reproduces_committed_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            ignore = shutil.ignore_patterns("__pycache__")
            shutil.copytree(here, os.path.join(tmp, "tools/rolerules"), ignore=ignore)
            shutil.copytree(os.path.join(root, "data/rolerules"), os.path.join(tmp, "data/rolerules"))
            shutil.copytree(os.path.join(root, "eval"), os.path.join(tmp, "eval"))
            os.makedirs(os.path.join(tmp, "data/sources"))
            os.remove(os.path.join(tmp, "eval/role_rules_eval.jsonl"))
            subprocess.run([sys.executable, "-I", os.path.join(tmp, "tools/rolerules/convert.py")],
                           check=True, capture_output=True)
            for path in OUTPUTS:
                with open(os.path.join(root, path), "rb") as want, open(os.path.join(tmp, path), "rb") as got:
                    self.assertTrue(want.read() == got.read(), f"{path} differs from a fresh conversion: run tools/rolerules/convert.py. If a reference of eval/ changed, "
                                    "its new texts overlap training texts: the conversion drops those, take the texts out of the reference to keep the training file")


if __name__ == "__main__":
    unittest.main()
