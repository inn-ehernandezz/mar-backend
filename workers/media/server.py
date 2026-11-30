"""Private HTTP adapter for document extraction and transcription."""

import csv
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import logging
import os
from pathlib import Path
import re
from tempfile import TemporaryDirectory
from threading import BoundedSemaphore
from zipfile import BadZipFile

from documents import FORMATS, Rejected, extract
from transcription import prepare_transcription, transcribe

MAX_BYTES = int(os.getenv("MAR_MEDIA_MAX_BYTES", str(100 << 20)))
SLOTS = BoundedSemaphore(int(os.getenv("MAR_MEDIA_MAX_CONCURRENT", "1")))
TRANSCRIPTION_SLOT = BoundedSemaphore(1)
LOGGER = logging.getLogger("mar-media")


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
        if self.path not in {"/extract", "/transcribe"}:
            self.reply(404, {"code": "not_found"})
            return
        media = self.path == "/transcribe"
        content_type = self.headers.get_content_type()
        suffix = FORMATS.get(content_type)
        valid_type = content_type.startswith(("audio/", "video/")) or content_type == "application/ogg"
        if not media:
            valid_type = bool(suffix)
        digest = self.headers.get("X-Content-SHA256", "")
        length = self.headers.get("Content-Length", "")
        kind = "media" if media else "document"
        if not valid_type or not re.fullmatch("[a-f0-9]{64}", digest) or not re.fullmatch(r"[0-9]{1,12}", length):
            self.reply(422, {"code": f"invalid_{kind}_request"})
            return
        size = int(length)
        if size > MAX_BYTES:
            self.reply(413, {"code": f"{kind}_too_large"})
            return
        slots = TRANSCRIPTION_SLOT if media else SLOTS
        if not slots.acquire(blocking=False):
            self.reply(503, {"code": "extractor_busy"})
            return
        try:
            with TemporaryDirectory(prefix=f"mar-{kind}-") as tmp:
                path = Path(tmp) / ("source" if media else "document" + suffix)
                self.receive(path, size, digest, kind)
                result = transcribe(path, Path(tmp) / "audio.wav") if media else extract(path)
            self.reply(200, {"fragments": result})
        except (BrokenPipeError, ConnectionResetError):
            LOGGER.info("El cliente cerró la conexión")
        except Rejected as exc:
            self.reply(422, {"code": str(exc)})
        except (BadZipFile, csv.Error, UnicodeError):
            self.reply(422, {"code": "invalid_document_format"})
        except Exception:
            LOGGER.exception("Fallo interno de extracción")
            self.reply(503, {"code": "extractor_unavailable"})
        finally:
            slots.release()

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
            LOGGER.info("El cliente cerró la conexión antes de recibir la respuesta")


if __name__ == "__main__":
    logging.basicConfig(level=logging.INFO)
    LOGGER.info("Whisper: %s", prepare_transcription())
    with ThreadingHTTPServer(("0.0.0.0", 8090), Handler) as server:
        server.serve_forever()
