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
from uuid import NAMESPACE_DNS, uuid4, uuid5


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


def run(base, index_base, resources_base, jobs_base, start_worker, restart_owners):
    tenant, other = (f"api-test-{uuid4().hex}" for _ in range(2))
    boundary = uuid4().hex
    resources = "/v1/resources"

    def upload(key, content, status=202, filename="sales.csv", content_type="text/csv", request_id=None):
        prefix = (
            f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; "
            f"filename=\"{filename}\"\r\nContent-Type: {content_type}\r\n\r\n"
        ).encode()
        request_id = str(request_id or uuid4())
        result, headers = request(
            base, "POST", resources, status, tenant=tenant,
            body=prefix + content + f"\r\n--{boundary}--\r\n".encode(),
            headers={"Idempotency-Key": key, "Content-Type": f"multipart/form-data; boundary={boundary}",
                     "X-Request-ID": request_id},
        )
        require(headers.get_all("X-Request-ID") == [request_id], "Request ID changed across the gateway")
        if status >= 400:
            require(result["request_id"] == request_id, "Error body lost request correlation")
        if status == 202:
            require(headers.get("Location") == "/v1/jobs/" + result["job_id"], "Incorrect job location")
            require(headers.get("Idempotency-Key") == key, "Missing idempotency key")
        return result

    upload("unsupported", b"\x00" * 512, 415, filename="sales.exe")
    upload("too-large", b"x" * MAX_BODY_BYTES, 413)
    cancelled = upload("cancel", CSV)
    cancelled_path = "/v1/jobs/" + cancelled["job_id"]
    private_cancelled = "/internal/v1/jobs/" + cancelled["job_id"]
    stale, _ = request(jobs_base, "GET", private_cancelled, 200, tenant=tenant)
    request(base, "GET", private_cancelled, 404, tenant=tenant)
    request(jobs_base, "GET", private_cancelled, 401)
    request(jobs_base, "GET", private_cancelled, 404, tenant=other)
    request(jobs_base, "PUT", private_cancelled, 409, tenant=tenant,
            body={"job": {**stale, "status": "CANCELLED"}, "etag": stale["etag"]})
    for _ in range(2):
        result, _ = request(base, "POST", cancelled_path + "/cancel", 200, tenant=tenant)
        require(result["status"] == "CANCELLED", f"Unexpected cancellation: {result}")

    request(jobs_base, "PUT", private_cancelled, 409, tenant=tenant,
            body={"job": stale, "etag": stale["etag"]})

    video = upload("video", VIDEO, filename="gate.mp4", content_type="video/mp4")
    video_job = "/v1/jobs/" + video["job_id"]
    audio = upload("audio", AUDIO, filename="meeting.wav", content_type="audio/wav")
    audio_job = "/v1/jobs/" + audio["job_id"]
    image = upload("image", IMAGE, filename="gate.png", content_type="image/png")
    image_job = "/v1/jobs/" + image["job_id"]
    submission = upload("upload", CSV)
    index_command = {"job_id": submission["job_id"], "resource_id": submission["resource_id"], "attempt": 1}
    index_publish = "/internal/v1/index/publish"
    request(base, "POST", index_publish, 404, tenant=tenant, body=index_command)
    request(index_base, "POST", index_publish, 401, body=index_command)
    request(index_base, "POST", index_publish, 404, tenant=other, body=index_command)
    request(index_base, "POST", index_publish, 409, tenant=tenant, body=index_command)
    replay = upload("upload", CSV)
    require(all(replay[key] == submission[key] for key in ("job_id", "resource_id")), "Upload replay changed IDs")
    upload("upload", CSV.replace(b",2", b",3"), 409)
    resource_id = submission["resource_id"]
    resource = resources + "/" + resource_id
    job = "/v1/jobs/" + submission["job_id"]
    original = "/internal/v1/resources/" + resource_id + "/original"
    request(base, "GET", original, 404, tenant=tenant)
    request(resources_base, "GET", original, 401)
    request(resources_base, "GET", original, 404, tenant=other)
    with urlopen(Request(resources_base + original, headers={"X-Tenant-ID": tenant}), timeout=10) as response:
        require(response.read() == CSV, "Original differs from the uploaded bytes")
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
    def deterministic_id(*parts):
        return str(uuid5(NAMESPACE_DNS, "\x1f".join(parts) + "\x1f"))

    recovery_key = "recover-upload"
    recovery_id = deterministic_id("mar-ingestion", tenant, recovery_key)
    recovery_request = uuid4()
    recovery_reindex_id = deterministic_id("mar-document", tenant, resource_id, "recover-reindex")

    def during_outage():
        request(base, "GET", job, 503, tenant=tenant)
        request(base, "GET", resource, 200, tenant=tenant)
        upload(recovery_key, CSV, 503, request_id=recovery_request)
        request(base, "POST", resource + "/index", 503, tenant=tenant,
                headers={"Idempotency-Key": "recover-reindex"})

    restart_owners(during_outage)
    for recovered in (recovery_id, recovery_reindex_id):
        path = "/v1/jobs/" + recovered
        deadline = monotonic() + 30
        while monotonic() < deadline:
            try:
                request(base, "GET", path, 200, tenant=tenant)
                break
            except AssertionError:
                sleep(0.25)
        completed(path)
    recovered, _ = request(jobs_base, "GET", "/internal/v1/jobs/" + recovery_id, 200, tenant=tenant)
    require(recovered["request_id"] == str(recovery_request), "Reconciliation lost the original request ID")
    require(upload(recovery_key, CSV)["job_id"] == recovery_id, "Recovered upload replay changed job ID")
    print("API end-to-end checks passed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("api_binary")
    parser.add_argument("worker_binary")
    parser.add_argument("--port", type=int, default=18080)
    parser.add_argument("--index-port", type=int, default=18081)
    parser.add_argument("--resources-port", type=int, default=18083)
    parser.add_argument("--jobs-port", type=int, default=18084)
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
            MAR_TABLE_SUBMISSIONS=f"marsubmissions{run_id}",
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

        def start(binary, route="", *, command=(), settings=None):
            process = Popen([binary, *command], env={**env, "MAR_WORKER_ROUTE": route, **(settings or {})})
            stack.callback(stop_process, process)
            return process

        base = f"http://127.0.0.1:{args.port}"
        index_host = f"127.0.0.1:{args.index_port}"
        resources_host = f"127.0.0.1:{args.resources_port}"
        jobs_host = f"127.0.0.1:{args.jobs_port}"
        index_base, resources_base, jobs_base = (f"http://{host}" for host in (index_host, resources_host, jobs_host))
        unreachable_blob = "http://127.0.0.1:1/devstoreaccount1"
        unreachable_table = "http://127.0.0.1:1/devstoreaccount1"
        actual_table = env["MAR_TABLE_ENDPOINT"]

        def start_jobs():
            process = start(args.api_binary, command=("jobs",), settings={
                "MAR_HTTP_ADDR": jobs_host, "MAR_BLOB_ENDPOINT": unreachable_blob,
                "MAR_TABLE_ENDPOINT": actual_table, "MAR_RESOURCES_URL": "", "MAR_JOBS_URL": "", "MAR_INDEX_URL": "",
            })
            wait_ready(jobs_base, process)
            return process

        def start_resources():
            process = start(args.api_binary, command=("resources",), settings={
                "MAR_HTTP_ADDR": resources_host, "MAR_TABLE_ENDPOINT": actual_table,
                "MAR_RESOURCES_URL": "", "MAR_JOBS_URL": jobs_base, "MAR_INDEX_URL": "",
                "MAR_SERVICEBUS_ENABLED": "false",
            })
            wait_ready(resources_base, process)
            return process

        jobs, resources = start_jobs(), start_resources()

        def restart_owners(during_outage):
            nonlocal jobs, resources
            stop_process(jobs)
            during_outage()
            stop_process(resources)
            jobs, resources = start_jobs(), start_resources()

        # Only the owners can use their tables. Only the index can use Qdrant.
        env.update(MAR_JOBS_URL=jobs_base, MAR_RESOURCES_URL=resources_base, MAR_TABLE_ENDPOINT=unreachable_table)
        wait_ready(index_base, start(args.api_binary, command=("index",), settings={"MAR_HTTP_ADDR": index_host}))
        env.update(MAR_INDEX_URL=index_base, MAR_QDRANT_URL="http://127.0.0.1:1")
        wait_ready(base, start(args.api_binary))
        run(base, index_base, resources_base, jobs_base, partial(start, args.worker_binary), restart_owners)



if __name__ == "__main__":
    main()
