import json
import unittest
from unittest.mock import patch

from PIL import Image, ImageDraw

from images import inspect_photo, photo_color


class PhotoInspectionTests(unittest.TestCase):
    @patch("images.visual_completion")
    @patch("images.load_image", return_value=Image.new("RGB", (100, 100)))
    def test_count_searches_the_other_side_and_discards_duplicate_boxes(self, load, complete):
        complete.side_effect = [
            json.dumps({"object": "conos", "boxes": [[100, 200, 300, 400], [105, 206, 300, 399]]}),
            json.dumps({"object": "conos", "boxes": [[200, 200, 600, 400]]}),
        ]
        result = inspect_photo("photo", "image/png", "¿Cuántos conos hay?", "", "")
        self.assertEqual(result["answer"], "2")
        self.assertIn("(600, 200, 800, 400)", result["observation"])

    def test_pixels_distinguish_burgundy_brown_and_yellow(self):
        image = Image.new("RGB", (120, 40), "#9c6a45")
        draw = ImageDraw.Draw(image)
        draw.rectangle((0, 0, 39, 39), fill="#632d47")
        draw.rectangle((80, 0, 119, 39), fill="#efbb21")
        self.assertEqual(photo_color(image, [0, 0, 333, 1000]), ("burgundy", "granate"))
        self.assertEqual(photo_color(image, [333, 0, 666, 1000]), ("brown", "marrón"))
        self.assertEqual(photo_color(image, [666, 0, 1000, 1000]), ("yellow", "amarillo"))
        self.assertIsNone(photo_color(image, [0, 0, 1000, 1000]))
