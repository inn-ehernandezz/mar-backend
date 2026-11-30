import sys
import unittest
from types import SimpleNamespace
from unittest.mock import patch

from transcription import rocm_segments, transcript_fragments


class TranscriptionTests(unittest.TestCase):
    def test_rocm_citations_follow_the_original_timeline(self):
        vad = SimpleNamespace(get_speech_timestamps=lambda samples, **kwargs: [
            {"start": 0, "end": 16000},
            {"start": 112000, "end": 144000},
        ])
        samples = [None] * 160000
        results = iter([
            {"chunks": [{"timestamp": (0, 0.5), "text": "Primera frase."}]},
            {"chunks": [{"timestamp": (0.5, None), "text": "Segunda frase."}]},
        ])
        with patch.dict(sys.modules, {"faster_whisper.vad": vad}), patch(
            "transcription.rocm_whisper", return_value=lambda *args, **kwargs: next(results),
        ):
            fragments = transcript_fragments(rocm_segments(samples), 10000)
        self.assertEqual(fragments, [
            {"text": "Primera frase.", "start_ms": 0, "end_ms": 500},
            {"text": "Segunda frase.", "start_ms": 7500, "end_ms": 9000},
        ])
