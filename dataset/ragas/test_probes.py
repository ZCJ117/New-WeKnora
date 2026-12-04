import unittest

from run_probes import evaluate_assertions


class EvaluateAssertionsTest(unittest.TestCase):
    def test_min_contexts_fails_below_value(self):
        failures, manual = evaluate_assertions(
            "答案", ["c1"], [{"type": "min_contexts", "value": 2}])
        self.assertEqual(len(failures), 1)
        self.assertFalse(manual)

    def test_min_valid_refs_counts_non_empty_contexts(self):
        failures, _ = evaluate_assertions(
            "答案", ["c1", "", "  "],
            [{"type": "min_valid_refs", "value": 2}])
        self.assertEqual(len(failures), 1)

    def test_keywords_any_passes_when_one_matches(self):
        failures, _ = evaluate_assertions(
            "Mermaid 在线版可以看", ["c1"],
            [{"type": "keywords_any", "value": ["Mermaid", "github"]}])
        self.assertEqual(failures, [])

    def test_keywords_all_requires_every_keyword(self):
        failures, _ = evaluate_assertions(
            "ANTHROPIC_API_KEY 已配置", ["c1"],
            [{"type": "keywords_all", "value": ["ANTHROPIC_API_KEY", "claude-sonnet-4-20250514"]}])
        self.assertEqual(len(failures), 1)

    def test_forbid_tags_checks_raw_answer(self):
        failures, _ = evaluate_assertions(
            "x<ref id='chunk://1'/>y", ["c1"],
            [{"type": "forbid_tags", "value": ["ref", "think"]}])
        self.assertEqual(len(failures), 1)

    def test_min_kb_tags_counts_public_citations(self):
        failures, _ = evaluate_assertions(
            'a<kb doc="d" chunk_id="c" kb_id="k"/>b', ["c1"],
            [{"type": "min_kb_tags", "value": 1}])
        self.assertEqual(failures, [])

    def test_max_answer_chars_uses_cleaned_length(self):
        failures, _ = evaluate_assertions(
            "<kb doc='d' chunk_id='c' kb_id='k'/>12345", ["c1"],
            [{"type": "max_answer_chars", "value": 5}])
        self.assertEqual(failures, [])

    def test_manual_flag_reported(self):
        _, manual = evaluate_assertions("答案", ["c1"], [{"type": "manual"}])
        self.assertTrue(manual)


def test_agent_request_body_contains_agent_id():
    from ragas_eval import agent_request_body
    body = agent_request_body("deep-agent", "kb-1", "question")
    assert body["agent_id"] == "deep-agent"
    assert body["agent_enabled"] is True
    assert body["knowledge_base_ids"] == ["kb-1"]
    assert body["query"] == "question"


if __name__ == "__main__":
    unittest.main()
