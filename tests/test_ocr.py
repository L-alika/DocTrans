import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
from scripts import rapidocr_wrapper as wrapper


@patch.object(wrapper, "detect_model_version", return_value="v6")
@patch.object(wrapper, "get_ocr_engine")
class TestOCR(unittest.TestCase):
    def test_duplicate_and_blank(self, engine, version):
        with tempfile.TemporaryDirectory() as tmp:
            paths = [Path(tmp) / f"{i}.png" for i in range(3)]
            for path, content in zip(paths, [b"abc", b"xyz", b"abc"]):
                path.write_bytes(content)
            engine.return_value.side_effect = [
                ([([[1, 2]], "档通", "0.98")], [0.1, 0.2]), (None, None)]
            pages = wrapper.process_images(paths)["pages"]
            self.assertEqual(len(pages), 3)
            self.assertEqual(engine.return_value.call_count, 2)
            self.assertEqual(pages[0], pages[2])
            self.assertEqual(pages[0][0]["confidence"], 0.98)
            self.assertEqual(pages[1], [])

    def test_failure_is_not_a_blank_page(self, engine, version):
        engine.return_value.side_effect = ValueError("decode failed")
        with self.assertRaisesRegex(RuntimeError, "第 1 页.*decode failed"):
            wrapper.process_images([__file__])
