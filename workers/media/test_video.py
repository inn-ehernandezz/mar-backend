import unittest
from unittest.mock import patch

from video import inspect_video, inspection_frames


class VideoInspectionTests(unittest.TestCase):
    @patch("video.sample_frames")
    def test_explicit_times_keep_distinct_frames_and_skip_out_of_range(self, sample):
        sample.side_effect = [{1010: "early"}, {5050: "late"}]
        self.assertEqual(
            inspection_frames("clip", 8, [1.0, 5.0, 9.0]),
            {1010: "early", 5050: "late"},
        )
        self.assertEqual([call.args[1] for call in sample.call_args_list], ["gte(t,1.0)", "gte(t,5.0)"])

    @patch("video.sample_frames")
    def test_second_scene_uses_detected_cut(self, sample):
        sample.side_effect = [{4067: "second"}, {0: "first"}]
        self.assertEqual(
            inspection_frames("clip", 8, ["first", "second"]),
            {0: "first", 4067: "second"},
        )
        self.assertIn("gt(scene,0.10)", sample.call_args_list[0].args[1])

    @patch("video.sample_frames", return_value={})
    def test_missing_scene_cut_produces_no_second_scene(self, sample):
        self.assertEqual(inspection_frames("clip", 8, ["second"]), {})
        sample.assert_called_once()

    @patch("video.compare_frame_observations")
    @patch("video.inspection_frames", return_value={5000: "late", 1000: "early"})
    @patch("video.video_metadata", return_value=(True, 8))
    def test_observations_keep_their_own_timestamps(self, metadata, frames, inspect):
        inspect.return_value = ["The figure is red on the left.", "The figure is blue on the right."]
        observations = inspect_video("clip", "What is shown at both instants?", ["first", "second"])
        self.assertEqual([item["start_ms"] for item in observations], [1000, 5000])
        self.assertEqual([item["text"] for item in observations], [
            "The figure is red on the left.", "The figure is blue on the right.",
        ])
        inspect.assert_called_once_with([(1000, "early"), (5000, "late")], "What is shown at both instants?")

    @patch("video.visual_completion")
    @patch("video.load_image", return_value="image")
    @patch("video.inspection_frames", return_value={4000: "late", 0: "early"})
    @patch("video.video_metadata", return_value=(True, 8))
    def test_figure_comparison_uses_structured_observations(self, metadata, frames, load, complete):
        complete.return_value = ('{"earlier":{"shape":"square","color":"blue","side":"left"},'
                                 '"later":{"shape":"square","color":"orange","side":"right"}}')
        result = inspect_video("clip", "¿Cómo cambia la figura entre las dos escenas?", ["first", "second"])
        self.assertEqual([frame["start_ms"] for frame in result], [0, 4000])
        self.assertTrue(all(frame["figure_observation"] for frame in result))
        self.assertIn("azul, a la izquierda", result[0]["text"])
        self.assertIn("naranja, a la derecha", result[1]["text"])
        complete.assert_called_once()
