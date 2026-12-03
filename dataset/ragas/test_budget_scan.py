import unittest

from budget_scan import truncate_contexts


class TruncateContextsTest(unittest.TestCase):
    def test_stops_before_exceeding_budget(self):
        self.assertEqual(truncate_contexts(["a" * 60, "b" * 60, "c" * 60], 150),
                         ["a" * 60, "b" * 60])

    def test_keeps_first_context_even_when_too_large(self):
        self.assertEqual(truncate_contexts(["a" * 200, "b"], 100), ["a" * 200])

    def test_zero_budget_keeps_all(self):
        self.assertEqual(truncate_contexts(["a", "b"], 0), ["a", "b"])


if __name__ == "__main__":
    unittest.main()
