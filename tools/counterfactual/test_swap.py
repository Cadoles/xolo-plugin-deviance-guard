import unittest

from swap import keep


class SwapTest(unittest.TestCase):
    lines = [f"{i}\n" for i in range(5000)]

    def test_as_many_pairs_leave_as_squares_come(self):
        for n in (0, 1, 1600, 1936):
            self.assertEqual(len(keep(self.lines, n)), len(self.lines) - n)

    def test_the_order_of_the_kept_pairs_does_not_change(self):
        kept = keep(self.lines, 1936)
        self.assertEqual(kept, sorted(kept, key=lambda l: int(l)))

    def test_the_draw_does_not_change_from_one_run_to_the_next(self):
        self.assertEqual(keep(self.lines, 1936), keep(self.lines, 1936))

    def test_the_first_step_is_the_start_of_the_second(self):
        first, both = set(keep(self.lines, 1600)), set(keep(self.lines, 1936))
        self.assertTrue(both < first)

    def test_more_squares_than_pairs_is_an_error(self):
        with self.assertRaises(ValueError):
            keep(self.lines[:10], 11)


if __name__ == "__main__":
    unittest.main()
