"""Real service subprocess protocol over synthetic local components, no inference."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

from scripts import rapidocr_wrapper as wrapper
from unittest.mock import patch

SERVICE = Path(__file__).resolve().parents[1] / "scripts" / "rapidocr_service.py"


class TestRuntimeService(unittest.TestCase):
    def run_fixture(self, code, check=True):
        with tempfile.TemporaryDirectory() as name:
            base = Path(name)
            shutil.copyfile(SERVICE, base / SERVICE.name)
            (base / "rapidocr_wrapper.py").write_text(
                "def check_models(): return True\n"
                "def detect_model_version(): return 'v6'\n"
                "def process_images(images): raise AssertionError('unexpected OCR')\n"
                + code, encoding="utf-8")
            args = [sys.executable, "-B", "-X", "utf8", str(base / SERVICE.name)]
            if check:
                args.append("--check-runtime")
            return subprocess.run(args, cwd=base,
                input='{"id":"1","action":"ping"}\n{"id":"2","action":"shutdown"}\n',
                encoding="utf-8", capture_output=True, timeout=5,
                env={**os.environ, "PYTHONUTF8": "1"})

    def test_explicit_and_resident_initialized_only(self):
        for check in (True, False):
            with self.subTest(check=check):
                run = self.run_fixture("def get_ocr_engine(): return object()\n", check)
                self.assertEqual(run.returncode, 0, run.stderr)
                rows = [json.loads(s) for s in run.stdout.splitlines()]
                self.assertTrue(rows[0]["engine_initialized"])
                self.assertEqual(rows[0]["status"], "initialized" if check else "ready")
                self.assertEqual(rows[0]["model_version"], "v6")
                if not check:
                    self.assertEqual(rows[0]["id"], "1")
                    self.assertTrue(rows[1]["shutdown"])

    def test_failed_initialization_never_ready(self):
        for body in ("raise RuntimeError('初始化失败 synthetic')", "raise SystemExit(2)", "return None"):
            for check in (True, False):
                with self.subTest(body=body, check=check):
                    run = self.run_fixture("def get_ocr_engine(): " + body + "\n", check)
                    self.assertNotEqual(run.returncode, 0)
                    row = json.loads(run.stdout)
                    self.assertFalse(row["ok"])
                    self.assertNotIn("engine_initialized", row)
                    self.assertNotIn("status", row)
                    if "RuntimeError" in body:
                        self.assertIn("初始化失败 synthetic", row["error"])

    def test_real_wrapper_static_local_model_requirements(self):
        with tempfile.TemporaryDirectory() as name, patch.object(wrapper, "MODEL_DIR", Path(name)), patch.object(wrapper, "FORCE_VERSION", "v6"), patch.object(wrapper, "_model_version", None):
            paths = wrapper.get_model_paths("v6")
            for key, path in paths.items():
                path.write_bytes(b"synthetic model" * 100 if key != "dict" else "中文\n".encode())
            self.assertTrue(wrapper.check_models())
            paths["dict"].unlink()
            self.assertFalse(wrapper.check_models())
            with self.assertRaisesRegex(RuntimeError, "模型/字典文件不完整"):
                wrapper.get_ocr_engine()  # fails before importing inference package
            paths["dict"].write_bytes(b"a")
            paths["cls"].unlink()
            paths["cls"].mkdir()
            self.assertFalse(wrapper.check_models())
            paths["cls"].rmdir()
            paths["cls"].write_bytes(b"version https://git-lfs.github.com/spec/v1\n" * 40)
            self.assertFalse(wrapper.check_models())
