"""Exercise the API and worker against disposable local storage and messaging."""

import argparse
import hashlib
from contextlib import ExitStack
from functools import partial
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
from subprocess import Popen, TimeoutExpired
from threading import Thread
from time import monotonic, sleep
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen
from uuid import uuid4


CSV = b"id_venta,unidades\nV0003,2\n"
ROW = "id_venta: V0003 | unidades: 2"
FIXTURES = Path(__file__).resolve().parents[1] / "evaluation"
IMAGE = (FIXTURES / "gate.png").read_bytes()
AUDIO = (FIXTURES / "meeting.wav").read_bytes()
VIDEO = (FIXTURES / "gate.mp4").read_bytes()
MAX_BODY_BYTES = 256 << 10


class InferenceFixture(BaseHTTPRequestHandler):
    def __init__(self, *args, role):
        self.role = role
        super().__init__(*args)

    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        status = 200
        if self.role == "documents" and self.path == "/extract" and body == CSV:
            self.server.extractions += 1
            if self.server.extractions == 1:
                status, result = 503, {"error": "temporary extractor failure"}
            else:
                result = {"fragments": [{"text": ROW, "cells": "row 2"}]}
        elif self.role == "images" and self.path == "/image" and body == IMAGE:
            result = {"fragments": [{"text": "A sign reading Gate 42"}]}
        elif self.role == "audio" and self.path == "/transcribe" and body == AUDIO:
            result = {"fragments": [{"text": "The meeting starts at noon", "start_ms": 0, "end_ms": 1000}]}
        elif self.role == "video" and self.path == "/transcribe" and body == VIDEO:
            self.server.extractions += 1
            if self.server.extractions == 1:
                status, result = 503, {"error": "temporary video extractor failure"}
            else:
                result = {"fragments": [{"text": "Gate 42", "start_ms": 0, "end_ms": 1000}]}
        elif self.role == "shared" and self.path == "/v1/embeddings":
            result = {"data": [
                {"index": index, "embedding": [1] + [0] * 1023}
                for index, _ in enumerate(json.loads(body)["input"])
            ]}
        else:
            status, result = 404, {"error": "unexpected inference request"}
        payload = json.dumps(result).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def request(base, method, path, expected, *, tenant=None, body=None, headers=None):
    headers = dict(headers or {})
    if tenant is not None:
        headers["X-Tenant-ID"] = tenant
    if isinstance(body, dict):
        headers["Content-Type"] = "application/json"
        body = json.dumps(body).encode()
    req = Request(base + path, data=body, headers=headers, method=method)
    try:
        response = urlopen(req, timeout=10)
    except HTTPError as error:
        response = error
    with response:
        payload = response.read()
        require(response.code == expected, f"{method} {path}: expected {expected}, got {response.code}: {payload!r}")
        result = json.loads(payload)
        if expected >= 400:
            require(result.get("code") and result.get("request_id"), f"Invalid error response: {result}")
        return result, response.headers


def wait_ready(base, process):
    deadline = monotonic() + 60
    failure = None
    while monotonic() < deadline and process.poll() is None:
        try:
            request(base, "GET", "/health/ready", 200)
            return
        except (URLError, TimeoutError, AssertionError) as error:
            failure = error
            sleep(1)
    raise RuntimeError(f"API did not become ready (exit={process.poll()}): {failure}")


def stop_process(process):
    if process.poll() is None:
        process.terminate()
    try:
        process.wait(timeout=10)
    except TimeoutExpired:
        process.kill()
        process.wait()


def run(base, start_worker):
    tenant, other = (f"api-test-{uuid4().hex}" for _ in range(2))
    boundary = uuid4().hex
    resources = "/v1/resources"

    def upload(key, content, status=202, filename="sales.csv", content_type="text/csv"):
        prefix = (
            f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; "
            f"filename=\"{filename}\"\r\nContent-Type: {content_type}\r\n\r\n"
        ).encode()
        result, headers = request(
            base, "POST", resources, status, tenant=tenant,
            body=prefix + content + f"\r\n--{boundary}--\r\n".encode(),
            headers={"Idempotency-Key": key, "Content-Type": f"multipart/form-data; boundary={boundary}"},
        )
        if status == 202:
            require(headers.get("Location") == "/v1/jobs/" + result["job_id"], "Incorrect job location")
            require(headers.get("Idempotency-Key") == key, "Missing idempotency key")
        return result

    upload("unsupported", b"\x00" * 512, 415, filename="sales.exe")
    upload("too-large", b"x" * MAX_BODY_BYTES, 413)
    cancelled = upload("cancel", CSV)
    cancelled_path = "/v1/jobs/" + cancelled["job_id"]
    for _ in range(2):
        result, _ = request(base, "POST", cancelled_path + "/cancel", 200, tenant=tenant)
        require(result["status"] == "CANCELLED", f"Unexpected cancellation: {result}")

    video = upload("video", VIDEO, filename="gate.mp4", content_type="video/mp4")
    video_job = "/v1/jobs/" + video["job_id"]
    audio = upload("audio", AUDIO, filename="meeting.wav", content_type="audio/wav")
    audio_job = "/v1/jobs/" + audio["job_id"]
    image = upload("image", IMAGE, filename="gate.png", content_type="image/png")
    image_job = "/v1/jobs/" + image["job_id"]
    submission = upload("upload", CSV)
    replay = upload("upload", CSV)
    require(all(replay[key] == submission[key] for key in ("job_id", "resource_id")), "Upload replay changed IDs")
    upload("upload", CSV.replace(b",2", b",3"), 409)
    resource_id = submission["resource_id"]
    resource = resources + "/" + resource_id
    job = "/v1/jobs/" + submission["job_id"]
    question = {"query": "How many units were sold in sale V0003?", "resource_id": resource_id}

    operations = [
        ("POST", resources), ("GET", resource), ("POST", resource + "/index"),
        ("GET", job), ("POST", job + "/cancel"), ("POST", "/v1/search"), ("POST", "/v1/queries"),
    ]
    for method, path in operations:
        request(base, method, path, 401)
    for method, path in operations[1:5]:
        request(base, method, path, 404, tenant=other)
    for method, path in [
        ("GET", resources + "/invalid"), ("POST", resources + "/invalid/index"),
        ("GET", "/v1/jobs/invalid"), ("POST", "/v1/jobs/invalid/cancel"),
    ]:
        request(base, method, path, 400, tenant=tenant)
    for path in ("/v1/search", "/v1/queries"):
        request(base, "POST", path, 400, tenant=tenant, body={"query": ""})
        request(base, "POST", path, 413, tenant=tenant, body={"query": "x" * 17000})

    document_worker = start_worker("documents")

    def completed(path, worker=document_worker):
        deadline = monotonic() + 90
        last = None
        while monotonic() < deadline and worker.poll() is None:
            last, _ = request(base, "GET", path, 200, tenant=tenant)
            if last["status"] == "COMPLETED":
                require(last["progress"] == 100, f"Incomplete progress: {last}")
                return last
            require(last["status"] not in ("FAILED", "CANCELLED"), f"Job stopped: {last}")
            sleep(0.5)
        raise AssertionError(f"Job did not complete (worker exit={worker.poll()}): {last}")

    def still_queued(path):
        queued, _ = request(base, "GET", path, 200, tenant=tenant)
        require(queued["status"] == "QUEUED" and queued.get("attempts", 0) == 0,
                f"A worker from another queue claimed the job: {queued}")

    finished = completed(job)
    require(finished["attempts"] == 2, f"Expected recovery after one transient failure: {finished}")
    still_queued(video_job)
    still_queued(image_job)
    completed(image_job, start_worker("images"))
    still_queued(audio_job)
    completed(audio_job, start_worker("audio"))

    for submission, expected_text in ((image, "A sign reading Gate 42"), (audio, "The meeting starts at noon")):
        scope = {"query": expected_text, "resource_id": submission["resource_id"]}
        hits, _ = request(base, "POST", "/v1/search", 200, tenant=tenant, body=scope)
        require(any(expected_text in hit["text"] for hit in hits["results"]), f"Media evidence was not indexed: {hits}")

    video_worker = start_worker("video")
    deadline = monotonic() + 30
    while monotonic() < deadline and video_worker.poll() is None:
        retry, _ = request(base, "GET", video_job, 200, tenant=tenant)
        if retry.get("stage") == "retry_scheduled":
            break
        require(retry["status"] not in ("COMPLETED", "FAILED", "CANCELLED"), f"Expected a video retry: {retry}")
        sleep(0.1)
    else:
        raise AssertionError("Video retry was not scheduled")
    stop_process(video_worker)
    resumed = completed(video_job, start_worker("video"))
    require(resumed["attempts"] == 2, f"Expected the video worker to resume the scheduled retry: {resumed}")
    request(base, "POST", job + "/cancel", 409, tenant=tenant)
    result, _ = request(base, "GET", cancelled_path, 200, tenant=tenant)
    require(result["status"] == "CANCELLED", f"Worker changed the cancelled job: {result}")

    metadata, _ = request(base, "GET", resource, 200, tenant=tenant)
    require(metadata["resource_id"] == resource_id and metadata["file_name"] == "sales.csv"
            and metadata["content_sha256"] == hashlib.sha256(CSV).hexdigest(),
            f"Unexpected resource metadata: {metadata}")

    def reindex():
        return request(base, "POST", resource + "/index", 202, tenant=tenant,
                       headers={"Idempotency-Key": "reindex"})[0]

    indexed = reindex()
    require(indexed["job_id"] != submission["job_id"] and indexed["resource_id"] == resource_id,
            f"Unexpected reindex job: {indexed}")
    require(reindex()["job_id"] == indexed["job_id"], "Reindex replay changed job ID")
    completed("/v1/jobs/" + indexed["job_id"])

    for scope, expected in ((tenant, True), (other, False)):
        hits, _ = request(base, "POST", "/v1/search", 200, tenant=scope, body=question)
        require(bool(hits["results"]) == expected, f"Unexpected search results: {hits}")
        for hit in hits["results"]:
            require(hit["resource_id"] == resource_id and ROW in hit["text"], f"Unexpected hit: {hit}")
        answer, _ = request(base, "POST", "/v1/queries", 200, tenant=scope, body=question)
        if expected:
            require(answer["status"] == "answered" and answer["answer"] == "2"
                    and len(answer["sources"]) == 1
                    and answer["sources"][0]["resource_id"] == resource_id
                    and answer["sources"][0]["cells"] == "row 2", f"Unexpected cited answer: {answer}")
        else:
            require(answer["status"] == "insufficient_evidence" and not answer["sources"],
                    f"Unexpected answer outside tenant: {answer}")
    print("API end-to-end checks passed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("api_binary")
    parser.add_argument("worker_binary")
    parser.add_argument("--port", type=int, default=18080)
    args = parser.parse_args()
    with ExitStack() as stack:
        endpoints = {}
        for role in ("shared", "documents", "images", "audio", "video"):
            handler = partial(InferenceFixture, role=role)
            fixture = stack.enter_context(HTTPServer(("127.0.0.1", 0), handler))
            fixture.extractions = 0
            Thread(target=fixture.serve_forever, daemon=True).start()
            stack.callback(fixture.shutdown)
            endpoints[role] = f"http://127.0.0.1:{fixture.server_port}"
        model = endpoints["shared"]
        env = {key: value for key, value in os.environ.items() if not key.startswith("MAR_")}
        run_id = uuid4().hex
        env.update(
            MAR_ENV="test",
            MAR_TABLE_JOBS=f"marjobs{run_id}",
            MAR_TABLE_RESOURCES=f"marresources{run_id}",
            MAR_QDRANT_URL=os.getenv("MAR_TEST_QDRANT_URL", "http://127.0.0.1:6334"),
            MAR_BLOB_ENDPOINT=os.getenv("MAR_TEST_BLOB_ENDPOINT", "http://127.0.0.1:10000/devstoreaccount1"),
            MAR_TABLE_ENDPOINT=os.getenv("MAR_TEST_TABLE_ENDPOINT", "http://127.0.0.1:10002/devstoreaccount1"),
            MAR_HTTP_ADDR=f"127.0.0.1:{args.port}",
            MAR_HTTP_MAX_BODY_BYTES=str(MAX_BODY_BYTES),
            MAR_SERVICEBUS_ENABLED="true",
            MAR_SERVICEBUS_QUEUE_DOCUMENTS="documents",
            MAR_SERVICEBUS_QUEUE_IMAGES="images",
            MAR_SERVICEBUS_QUEUE_AUDIO="audio",
            MAR_SERVICEBUS_QUEUE_VIDEO="video",
            MAR_SERVICEBUS_CONNECTION_STRING=(
                f"Endpoint=sb://127.0.0.1:{os.getenv('MAR_TEST_SERVICEBUS_PORT', '5672')};"
                "SharedAccessKeyName=RootManageSharedAccessKey;"
                "SharedAccessKey=SAS_KEY_VALUE;UseDevelopmentEmulator=true"
            ),
            MAR_PROCESSING_ENABLED="true",
            MAR_PROCESSING_EXTRACTOR_URL=model,
            MAR_PROCESSING_DOCUMENT_EXTRACTOR_URL=endpoints["documents"],
            MAR_PROCESSING_IMAGE_EXTRACTOR_URL=endpoints["images"],
            MAR_PROCESSING_AUDIO_EXTRACTOR_URL=endpoints["audio"],
            MAR_PROCESSING_VIDEO_EXTRACTOR_URL=endpoints["video"],
            MAR_MODEL_BGE_M3_URL=model,
            MAR_MODEL_BGE_M3_REVISION="5617a9f61b028005a4858fdac845db406aefb181",
            MAR_MODEL_QWEN3_URL=model,
            MAR_MODEL_RERANKER_URL=model,
        )

        def start(binary, route=""):
            process = Popen([binary], env={**env, "MAR_WORKER_ROUTE": route})
            stack.callback(stop_process, process)
            return process

        base = f"http://127.0.0.1:{args.port}"
        wait_ready(base, start(args.api_binary))
        run(base, partial(start, args.worker_binary))


if __name__ == "__main__":
    main()
