import unittest

from ragas_eval import merge_missing

NAN = float("nan")


class MergeMissingTest(unittest.TestCase):
    def test_fills_only_missing_cells(self):
        primary = [{"user_input": "q", "faithfulness": NAN, "answer_relevancy": 0.5}]
        fallback = [{"user_input": "q", "faithfulness": 0.9, "answer_relevancy": 0.1}]
        merged, filled = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["faithfulness"], 0.9)
        self.assertEqual(merged[0]["answer_relevancy"], 0.5)
        self.assertEqual(filled, 1)

    def test_leaves_unmatched_rows_untouched(self):
        primary = [{"user_input": "q1", "faithfulness": NAN}]
        fallback = [{"user_input": "q2", "faithfulness": 0.9}]
        merged, filled = merge_missing(primary, fallback)
        self.assertTrue(merged[0]["faithfulness"] != merged[0]["faithfulness"])  # still NaN
        self.assertEqual(filled, 0)

    def test_treats_none_and_nan_string_as_missing(self):
        primary = [{"user_input": "q", "context_precision": None, "context_recall": "nan"}]
        fallback = [{"user_input": "q", "context_precision": 0.7, "context_recall": 0.8}]
        merged, filled = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["context_precision"], 0.7)
        self.assertEqual(merged[0]["context_recall"], 0.8)
        self.assertEqual(filled, 2)

    def test_records_which_metrics_came_from_the_backup(self):
        primary = [{"user_input": "q", "faithfulness": NAN}]
        fallback = [{"user_input": "q", "faithfulness": 0.9}]
        merged, _ = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["fallback_filled"], "faithfulness")


if __name__ == "__main__":
    unittest.main()
