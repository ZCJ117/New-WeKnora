import unittest

from precision_ablation import elbow_k, simulate_contexts


class ElbowKTest(unittest.TestCase):
    def test_cliff(self):
        self.assertEqual(elbow_k([0.9, 0.8, 0.7, 0.2, 0.1], 0.35, 2, 5), 3)

    def test_min_keep(self):
        self.assertEqual(elbow_k([0.9, 0.1, 0.1, 0.1, 0.1], 0.35, 4, 5), 4)

    def test_flat(self):
        self.assertEqual(elbow_k([0.5] * 10, 0.35, 4, 10), 10)

    def test_negative_floor_disables(self):
        self.assertEqual(elbow_k([0.9, 0.1], -1, 4, 2), 2)

    def test_zero_scores_use_limit(self):
        self.assertEqual(elbow_k([0.0, 0.0, 0.0], 0.35, 2, 3), 3)


class SimulateContextsTest(unittest.TestCase):
    def test_top_k_without_scores_keeps_prefix(self):
        contexts = ["a", "b", "c"]
        self.assertEqual(simulate_contexts(contexts, None, 2), ["a", "b"])

    def test_reorders_by_score_then_elbows(self):
        contexts = list("abcdef")
        scores = [0.1, 0.9, 0.8, 0.2, 0.7, 0.05]
        # sorted scores: .9(c1), .8(c2), .7(c4), .2(c3), .1(c0), .05(c5)
        # top*.5=.45 -> 3 rows; min_keep=2
        self.assertEqual(simulate_contexts(contexts, scores, 10, 0.5, 2),
                         [contexts[1], contexts[2], contexts[4]])

    def test_mismatched_scores_falls_back_to_prefix(self):
        contexts = ["a", "b", "c"]
        self.assertEqual(simulate_contexts(contexts, [0.9], 2), ["a", "b"])


if __name__ == "__main__":
    unittest.main()
