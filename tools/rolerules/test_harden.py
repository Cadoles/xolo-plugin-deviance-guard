import unittest

from harden import harden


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


if __name__ == "__main__":
    unittest.main()
