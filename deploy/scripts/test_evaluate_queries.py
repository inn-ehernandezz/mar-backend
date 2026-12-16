"""Regression tests for the benchmark scoring and legacy review mode."""

import importlib.util
from pathlib import Path
import tempfile
import unittest


spec = importlib.util.spec_from_file_location(
    "evaluate_queries", Path(__file__).with_name("evaluate-queries.py")
)
evaluator = importlib.util.module_from_spec(spec)
spec.loader.exec_module(evaluator)


class EvaluationTest(unittest.TestCase):
    def test_scoped_citation_and_literal_answer(self):
        case = {"answer_pattern": r"\b30\b", "citation": {"page": 1, "text_pattern": "30 days"}}
        evidence = {"resource_id": "expected", "pages": [1], "text": "Returns within 30 days."}
        result = {"status": "answered", "answer": "30 days", "sources": [evidence]}
        self.assertEqual(evaluator.score(case, result, "expected"), {"answer": True, "citation": True})
        result["sources"].append({**evidence, "resource_id": "other"})
        self.assertFalse(evaluator.score(case, result, "expected")["citation"])
        result.update(answer="130 days", sources=[{**evidence, "pages": [2]}])
        self.assertEqual(evaluator.score(case, result, "expected"), {"answer": False, "citation": False})

    def test_time_window_and_abstention(self):
        citation = {"window_ms": [0, 1000], "section": "Video frame"}
        source = {"start_ms": 500, "end_ms": 1200, "section": "Video frame"}
        self.assertTrue(evaluator.matches_citation(source, citation))
        self.assertFalse(evaluator.matches_citation({**source, "start_ms": 1000}, citation))
        self.assertFalse(evaluator.matches_citation({**source, "section": "Transcript"}, citation))
        result = {"status": "insufficient_evidence", "sources": []}
        self.assertEqual(evaluator.score({"abstain": True}, result, "expected"), {"abstention": True})
        result["sources"].append(source)
        self.assertEqual(evaluator.score({"abstain": True}, result, "expected"), {"abstention": False})

    def test_summary_excludes_errors_and_manual_answers(self):
        rows = [
            {"checks": {"answer": True, "citation": False}, "seconds": 1.0},
            {"checks": {"answer": None, "citation": True}, "seconds": 3.0},
            {"error": "Service unavailable"},
        ]
        summary = evaluator.summarize(rows)
        self.assertEqual(summary["checks"]["answer"], {"passed": 1, "checked": 1})
        self.assertEqual(summary["checks"]["citation"], {"passed": 1, "checked": 2})
        self.assertEqual(summary["manual_answer_reviews"], 1)
        self.assertEqual(summary["errors"], 1)
        self.assertEqual(summary["latency_samples"], 2)
        self.assertEqual(summary["p95_seconds"], 3.0)

    def test_legacy_spanish_csv(self):
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "legacy.csv"
            path.write_text(
                "Pregunta,Respuesta esperada,Fuente esperada\n¿Dónde?,Aquí,Página 1\n,,\nReview notes\n",
                encoding="utf-8-sig",
            )
            self.assertEqual(evaluator.load_cases(path), [{
                "Question": "¿Dónde?", "Expected answer": "Aquí", "Expected source": "Página 1",
            }])


if __name__ == "__main__":
    unittest.main()
