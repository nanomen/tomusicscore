"""Regression tests for normalization of small printed staves."""
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image, ImageDraw

ENGINE = Path(__file__).resolve().parents[1] / "engine.py"


class PhotoTest(unittest.TestCase):
    def normalize(self, lines):
        image = Image.new("RGB", (500, 180), "white")
        draw = ImageDraw.Draw(image)
        for y in lines:
            draw.line((20, y, 480, y), fill="black", width=2)
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "scan.png"
            target = Path(directory) / "out.png"
            image.save(source)
            proc = subprocess.run(
                [sys.executable, str(ENGINE), "photo", str(source), str(target)],
                capture_output=True, text=True, check=True,
            )
            with Image.open(target) as normalized:
                return normalized.size, proc.stdout.strip()

    def test_small_staff(self):
        self.assertEqual(self.normalize([35, 45, 55, 65, 75]), ((1000, 360), "small-staff"))

    def test_very_small_staff_uses_bounded_integer_enlargement(self):
        self.assertEqual(self.normalize([35, 40, 46, 51, 57]), ((2000, 720), "small-staff"))

    def test_normal_staff_and_unrelated_lines(self):
        for lines in ([25, 45, 65, 85, 105], [10, 39, 50, 60, 100], []):
            with self.subTest(lines=lines):
                self.assertEqual(self.normalize(lines), ((500, 180), ""))
