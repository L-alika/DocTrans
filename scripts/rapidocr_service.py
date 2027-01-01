#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
RapidOCR 常驻服务。

协议：
  Java 通过 stdin 每行发送一个 JSON 请求，服务通过 stdout 每行返回一个 JSON 响应。

请求示例：
  {"id":"1","action":"ocr","images":["D:/tmp/a.png"]}
  {"id":"2","action":"ping"}
  {"id":"3","action":"shutdown"}
"""

import json
import sys
import traceback

from rapidocr_wrapper import check_models, detect_model_version, get_ocr_engine, process_images


def write_response(response):
    print(json.dumps(response, ensure_ascii=False), flush=True)


def handle_request(request):
    request_id = request.get("id")
    action = request.get("action", "ocr")

    if action == "ping":
        return {
            "id": request_id,
            "ok": True,
            "status": "ready",
            "engine_initialized": True,
            "model_version": detect_model_version(),
        }

    if action == "shutdown":
        return {
            "id": request_id,
            "ok": True,
            "shutdown": True,
        }

    if action != "ocr":
        return {
            "id": request_id,
            "ok": False,
            "error": f"不支持的 action: {action}",
        }

    images = request.get("images") or []
    if isinstance(images, str):
        images = [images]
    if not images:
        return {
            "id": request_id,
            "ok": False,
            "error": "images 不能为空",
        }

    result = process_images(images)
    result["id"] = request_id
    result["ok"] = True
    return result


def initialize():
    # A successful ping must mean the actual engine initialized. No source
    # document or image is read.
    try:
        if not check_models():
            return {"ok": False, "error": "RapidOCR 模型文件不完整"}
        engine = get_ocr_engine()
        if engine is None:
            return {"ok": False, "error": "RapidOCR 未取得已初始化的引擎"}
        return {"ok": True, "status": "initialized", "engine_initialized": True, "model_version": detect_model_version()}
    except SystemExit:
        return {"ok": False, "error": "OCR 运行时或推理组件初始化失败"}
    except Exception as exc:
        return {"ok": False, "error": f"OCR 引擎初始化失败：{exc}"}


def main():
    initialized = initialize()
    if "--check-runtime" in sys.argv[1:]:
        write_response(initialized)
        return 0 if initialized["ok"] else 2
    if not initialized["ok"]:
        write_response(initialized)
        return 2
    print("[SERVICE] RapidOCR service ready", file=sys.stderr, flush=True)

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue

        try:
            request = json.loads(line)
            response = handle_request(request)
            write_response(response)
            if response.get("shutdown"):
                break
        except Exception as exc:
            request_id = None
            try:
                request_id = json.loads(line).get("id")
            except Exception:
                pass
            write_response({
                "id": request_id,
                "ok": False,
                "error": str(exc),
                "traceback": traceback.format_exc(),
            })

    return 0


if __name__ == "__main__":
    sys.exit(main())
