import unittest

import ragas_eval


class CleanAnswerTextTest(unittest.TestCase):
    def test_removes_think_block(self):
        self.assertEqual(
            ragas_eval.clean_answer_text("<think>secret draft</think>visible"),
            "visible",
        )

    def test_removes_kb_web_ref_tags(self):
        raw = '答案<kb doc="d" chunk_id="c" kb_id="k"/>完<web url="u"/>尾<ref id="chunk://1"/>'
        self.assertEqual(ragas_eval.clean_answer_text(raw), "答案完尾")

    def test_collapses_extra_blank_lines(self):
        self.assertEqual(ragas_eval.clean_answer_text("a\n\n\n\nb"), "a\n\nb")

    def test_keeps_plain_chinese_text(self):
        text = "Plan 模式禁止修改代码。"
        self.assertEqual(ragas_eval.clean_answer_text(text), text)

    def test_none_becomes_empty(self):
        self.assertEqual(ragas_eval.clean_answer_text(None), "")


class ArtifactPathTest(unittest.TestCase):
    def tearDown(self):
        ragas_eval.TAG = ""

    def test_untagged_paths(self):
        ragas_eval.TAG = ""
        self.assertEqual(ragas_eval.artifact_path("results", "jsonl"), "results.jsonl")

    def test_tagged_paths(self):
        ragas_eval.TAG = "p0"
        self.assertEqual(ragas_eval.artifact_path("results", "jsonl"), "results-p0.jsonl")
        self.assertEqual(ragas_eval.artifact_path("ragas_report", "csv"), "ragas_report-p0.csv")


class LimitItemsTest(unittest.TestCase):
    def test_zero_keeps_all(self):
        self.assertEqual(ragas_eval.limit_items([1, 2, 3], 0), [1, 2, 3])

    def test_positive_slices(self):
        self.assertEqual(ragas_eval.limit_items([1, 2, 3], 2), [1, 2])


if __name__ == "__main__":
    unittest.main()
