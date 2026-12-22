"""Private HTTP adapter for document extraction and transcription."""

import csv
import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import logging
import math
import os
from pathlib import Path
import re
from tempfile import TemporaryDirectory
from threading import BoundedSemaphore
from zipfile import BadZipFile

from documents import FORMATS, Rejected, extract
from images import FORMATS as IMAGE_FORMATS, REGIONS, VISION_URL, extract_image, inspect_photo, prepare_images
from video import extract_video, inspect_video
import visual_embeddings
from transcription import prepare_transcription, transcribe

MAX_BYTES = int(os.getenv("MAR_MEDIA_MAX_BYTES", str(100 << 20)))
SLOTS = BoundedSemaphore(int(os.getenv("MAR_MEDIA_MAX_CONCURRENT", "1")))
TRANSCRIPTION_SLOT = BoundedSemaphore(1)
IMAGE_SLOT = BoundedSemaphore(1)
LOGGER = logging.getLogger("mar-media")
ROLE = os.getenv("MAR_MEDIA_ROLE", "all")
ROLE_PATHS = {
    "documents": ("/extract",),
    "images": ("/image", "/inspect-image", "/embed-visual-text"),
    "audio": ("/transcribe",),
    "video": ("/transcribe", "/inspect-video"),
}


def accepts_post(path: str, content_type: str) -> bool:
    paths = ROLE_PATHS.get(ROLE)
    if paths is not None and path not in paths:
        return False
    if ROLE == "audio":
        return content_type.startswith("audio/") or content_type == "application/ogg"
    if ROLE == "video":
        return content_type.startswith("video/")
    if ROLE == "shared":
        return path != "/extract" and not (path == "/transcribe" and content_type.startswith("video/"))
    return True


class Handler(BaseHTTPRequestHandler):
    def setup(self):
        super().setup()
        self.connection.settimeout(45)

    def do_GET(self):
        if self.path == "/health":
            self.reply(200, {"status": "ok"})
        else:
            self.reply(404, {"code": "not_found"})

    def do_POST(self):
        content_type = self.headers.get_content_type()
        if not accepts_post(self.path, content_type):
            self.reply(404, {"code": "not_found"})
            return
        if self.path == "/embed-visual-text":
            self.embed_visual_text()
            return
        if self.path not in {"/extract", "/transcribe", "/image", "/inspect-image", "/inspect-video"}:
            self.reply(404, {"code": "not_found"})
            return
        suffix = FORMATS.get(content_type)
        kind, slots, valid_type = "document", SLOTS, bool(suffix)
        if self.path == "/transcribe":
            kind, slots = "media", TRANSCRIPTION_SLOT
            valid_type = content_type.startswith(("audio/", "video/")) or content_type == "application/ogg"
        elif self.path in {"/image", "/inspect-image"}:
            kind, slots, valid_type = "image", IMAGE_SLOT, content_type in IMAGE_FORMATS
        elif self.path == "/inspect-video":
            kind, slots, valid_type = "video", IMAGE_SLOT, content_type.startswith("video/")
        digest = self.headers.get("X-Content-SHA256", "")
        length = self.headers.get("Content-Length", "")
        if not valid_type or not re.fullmatch("[a-f0-9]{64}", digest) or not re.fullmatch(r"[0-9]{1,12}", length):
            self.reply(422, {"code": f"invalid_{kind}_request"})
            return
        if self.path in {"/inspect-image", "/inspect-video"}:
            if not VISION_URL:
                self.reply(503, {"code": "vision_unavailable"})
                return
            try:
                question = base64.b64decode(self.headers.get("X-Image-Question", ""), validate=True).decode()
                value = self.headers.get("X-Video-Time", "")
                targets = []
                values = value.split(",") if value else []
                if len(values) > 2:
                    raise ValueError("too many video targets")
                for item in values:
                    target = item if item in {"first", "second", "last"} else float(item)
                    if isinstance(target, float) and (not math.isfinite(target) or target < 0):
                        raise ValueError("invalid timestamp")
                    targets.append(target)
                context = base64.b64decode(self.headers.get("X-Image-Context", ""), validate=True).decode()
            except ValueError:
                self.reply(422, {"code": "invalid_image_question"})
                return
            region = self.headers.get("X-Image-Region", "")
            if not question.strip() or len(question) > 1000 or len(context) > 500 or (region and region not in REGIONS):
                self.reply(422, {"code": "invalid_image_question"})
                return
        size = int(length)
        if size > MAX_BYTES:
            self.reply(413, {"code": f"{kind}_too_large"})
            return
        if not slots.acquire(timeout=5 if self.path == "/inspect-image" else 0):
            self.reply(503, {"code": "extractor_busy"})
            return
        try:
            with TemporaryDirectory(prefix=f"mar-{kind}-") as tmp:
                path = Path(tmp) / ("document" + suffix if kind == "document" else "source")
                self.receive(path, size, digest, kind)
                if kind == "media":
                    extractor = extract_video if VISION_URL and content_type.startswith("video/") else transcribe
                    result = extractor(path, Path(tmp) / "audio.wav")
                elif self.path == "/inspect-video":
                    result = inspect_video(path, question, targets)
                elif self.path == "/inspect-image":
                    self.reply(200, inspect_photo(path, content_type, question, region, context))
                    return
                elif kind == "image":
                    result = extract_image(path, content_type)
                else:
                    result = extract(path)
            self.reply(200, {"fragments": result})
        except (BrokenPipeError, ConnectionResetError):
            LOGGER.info("The client closed the connection")
        except Rejected as exc:
            self.reply(422, {"code": str(exc)})
        except (BadZipFile, csv.Error, UnicodeError):
            self.reply(422, {"code": "invalid_document_format"})
        except Exception:
            LOGGER.exception("Internal extraction failure")
            self.reply(503, {"code": "extractor_unavailable"})
        finally:
            slots.release()

    def embed_visual_text(self):
        if not visual_embeddings.ENABLED:
            self.reply(503, {"code": "visual_embeddings_disabled"})
            return
        length = self.headers.get("Content-Length", "")
        if not re.fullmatch(r"[0-9]{1,5}", length) or int(length) > 16000:
            self.reply(422, {"code": "invalid_visual_query"})
            return
        try:
            query = json.loads(self.rfile.read(int(length))).get("query")
            if not isinstance(query, str) or not query.strip() or len(query) > 1000:
                raise ValueError("invalid query")
        except (ValueError, AttributeError):
            self.reply(422, {"code": "invalid_visual_query"})
            return
        try:
            self.reply(200, {"vector": visual_embeddings.embed(text=query)})
        except Exception:
            LOGGER.exception("Visual embeddings failure")
            self.reply(503, {"code": "visual_embeddings_unavailable"})

    def receive(self, path, remaining, expected, kind):
        digest = hashlib.sha256()
        with path.open("wb") as output:
            while remaining:
                data = self.rfile.read(min(remaining, 64 << 10))
                if not data:
                    raise Rejected(f"truncated_{kind}")
                digest.update(data)
                output.write(data)
                remaining -= len(data)
        if digest.hexdigest() != expected:
            raise Rejected(f"{kind}_integrity_error")

    def reply(self, status, data):
        encoded = json.dumps(data, ensure_ascii=False, separators=(",", ":")).encode()
        try:
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(encoded)))
            self.end_headers()
            self.wfile.write(encoded)
        except (BrokenPipeError, ConnectionResetError):
            LOGGER.info("The client closed the connection before receiving the response")


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    if ROLE not in {"all", "shared", *ROLE_PATHS}:
        raise SystemExit("MAR_MEDIA_ROLE must be all, shared, documents, images, audio or video")
    if ROLE in {"all", "video"}:
        LOGGER.info("Whisper: %s", prepare_transcription())
    if ROLE in {"all", "shared", "images", "video"}:
        LOGGER.info("Vision model: %s", prepare_images())
        if visual_embeddings.ENABLED:
            visual_embeddings.embed(text="sample image")
            LOGGER.info("Visual embeddings: %s (CPU)", visual_embeddings.MODEL)
    with ThreadingHTTPServer(("0.0.0.0", 8090), Handler) as server:
        server.serve_forever()
