#!/usr/bin/env python3
"""Replay a review CSV or evaluate a versioned multimodal corpus."""

import argparse
import csv
import hashlib
import json
import math
import re
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import Request, urlopen
from uuid import UUID, uuid4


INPUT_COLUMNS = ("Question", "Expected answer", "Expected source")
LEGACY_COLUMNS = ("Pregunta", "Respuesta esperada", "Fuente esperada")
OUTPUT_COLUMNS = INPUT_COLUMNS + (
    "MAR answer", "MAR status", "Request ID", "Cited sources",
    "Accuracy", "Citation support", "Abstention", "Time (s)",
)


def load_cases(path: Path) -> list[dict[str, str]]:
    with path.open(encoding="utf-8-sig", newline="") as stream:
        reader = csv.DictReader(stream)
        headers = set(reader.fieldnames or [])
        columns = INPUT_COLUMNS if set(INPUT_COLUMNS).issubset(headers) else LEGACY_COLUMNS
        if not set(columns).issubset(headers):
            raise ValueError(f"{path} lacks the expected input columns")
        # Existing results may have review notes after the first empty row.
        cases = []
        for row in reader:
            if not any(row.values()):
                break
            case = {
                name: (row.get(column) or "").strip()
                for name, column in zip(INPUT_COLUMNS, columns, strict=True)
            }
            if not all(case.values()):
                raise ValueError(f"Missing question or reference on line {reader.line_num}")
            cases.append(case)
        if not cases:
            raise ValueError(f"{path} has no questions")
        return cases


def api_request(base_url, tenant, path, body=None, headers=None, timeout=90):
    headers = {"X-Tenant-ID": tenant, **(headers or {})}
    if isinstance(body, dict):
        headers["Content-Type"] = "application/json"
        body = json.dumps(body).encode()
    request = Request(base_url.rstrip("/") + path, data=body, headers=headers)
    with urlopen(request, timeout=timeout) as response:
        return json.load(response), response.headers.get("X-Request-ID", "")


def query(base_url, tenant, resource_id, question):
    start = time.monotonic()
    result, request_id = api_request(base_url, tenant, "/v1/queries", {
        "query": question, "resource_id": resource_id,
    })
    return result, request_id, time.monotonic() - start


def evaluate(case: dict[str, str], base_url: str, tenant: str, resource_id: str) -> dict:
    result, request_id, elapsed = query(base_url, tenant, resource_id, case["Question"])
    sources = result["sources"]
    status = result["status"]
    expected = case["Expected answer"].casefold()
    absent = any(
        expected == marker or expected.startswith((marker + ".", marker + ";", marker + ":"))
        for marker in ("not stated", "no consta")
    )
    abstained = status == "insufficient_evidence"
    if abstained:
        abstention = "Correct" if absent else "Available fact not answered"
    else:
        abstention = "Should have abstained" if absent else "Not applicable"
    if any(source["resource_id"] != resource_id for source in sources):
        support = "Outside requested document"
    elif sources:
        support = "Needs review"
    else:
        support = "No citation"

    return {
        **case, "MAR answer": result["answer"], "MAR status": status,
        "Request ID": request_id, "Cited sources": json.dumps(sources, ensure_ascii=False),
        "Accuracy": "Not evaluated" if abstained else "Needs review",
        "Citation support": support, "Abstention": abstention,
        "Time (s)": f"{elapsed:.3f}",
    }


def upload_fixture(base_url, tenant, path):
    content = path.read_bytes()
    boundary = uuid4().hex
    body = (
        f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{path.name}"'
        "\r\nContent-Type: application/octet-stream\r\n\r\n"
    ).encode() + content + f"\r\n--{boundary}--\r\n".encode()
    key = hashlib.sha256(path.name.encode() + b"\0" + content).hexdigest()
    result, _ = api_request(base_url, tenant, "/v1/resources", body, {
        "Content-Type": f"multipart/form-data; boundary={boundary}",
        "Idempotency-Key": f"rag-eval-v1-{key}",
    })
    return result["job_id"], result["resource_id"]


def wait_for_index(base_url, tenant, job_id, timeout):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        job, _ = api_request(base_url, tenant, f"/v1/jobs/{job_id}",
                             timeout=min(10, max(0.1, deadline - time.monotonic())))
        if job["status"] == "COMPLETED":
            return
        if job["status"] in {"FAILED", "CANCELLED"}:
            raise ValueError(f'Indexing {job["status"]}: {job.get("error_code", "")}')
        time.sleep(1)
    raise TimeoutError(f"Indexing did not finish in {timeout:g}s")


def matches_citation(source, expected):
    if "page" in expected and expected["page"] not in [source.get("page"), *source.get("pages", [])]:
        return False
    if "cells" in expected and source.get("cells") != expected["cells"]:
        return False
    if "section" in expected and source.get("section") != expected["section"]:
        return False
    if "text_pattern" in expected and not re.search(expected["text_pattern"], source.get("text", ""), re.I):
        return False
    if "window_ms" in expected:
        lower, upper = expected["window_ms"]
        start, end = source.get("start_ms"), source.get("end_ms")
        return start is not None and end is not None and start < end and start < upper and end > lower
    return True


def score(case, result, resource_id):
    sources = result["sources"]
    if case.get("abstain"):
        return {"abstention": result["status"] == "insufficient_evidence" and not sources}
    answered = result["status"] == "answered"
    checks = {
        "answer": (
            answered and bool(re.search(case["answer_pattern"], result["answer"], re.I))
            if "answer_pattern" in case else None
        ),
        "citation": answered and all(source["resource_id"] == resource_id for source in sources)
        and any(matches_citation(source, case["citation"]) for source in sources),
    }
    return checks


def summarize(rows):
    checks = {}
    for key in ("answer", "citation", "abstention"):
        values = [row["checks"][key] for row in rows
                  if row.get("checks", {}).get(key) is not None]
        checks[key] = {"passed": sum(values), "checked": len(values)}
    times = sorted(row["seconds"] for row in rows if "seconds" in row)
    return {
        "cases": len(rows),
        "errors": sum("error" in row for row in rows),
        "manual_answer_reviews": sum(row.get("checks", {}).get("answer", False) is None for row in rows),
        "checks": checks,
        "latency_samples": len(times),
        "p95_seconds": round(times[math.ceil(0.95 * len(times)) - 1], 3) if times else None,
    }


def run_corpus(args):
    with args.input.open(encoding="utf-8") as stream:
        corpus = json.load(stream)
    cases = corpus["cases"]
    if not cases or len({case["id"] for case in cases}) != len(cases):
        raise ValueError("The corpus must have cases with unique IDs")
    fixtures = {}
    for case in cases:
        name = case["fixture"]
        if Path(name).name != name or name in {"", ".", ".."}:
            raise ValueError(f"Expected a fixture filename: {name}")
        fixtures[name] = args.input.parent / name
        if "answer_pattern" in case:
            re.compile(case["answer_pattern"])
        if not case.get("abstain"):
            citation = case["citation"]
            if "text_pattern" in citation:
                re.compile(citation["text_pattern"])

    def prepare(path):
        job, resource = upload_fixture(args.base_url, args.tenant, path)
        wait_for_index(args.base_url, args.tenant, job, args.index_timeout)
        return resource

    with args.output.open("x", encoding="utf-8") as output:
        resources, errors = {}, {}
        # Submit and poll fixtures independently. Query serially to measure
        # latency without load generated by other benchmark queries.
        with ThreadPoolExecutor(max_workers=4) as executor:
            pending = {name: executor.submit(prepare, path) for name, path in fixtures.items()}
            for name, future in pending.items():
                try:
                    resources[name] = future.result()
                except (OSError, ValueError, KeyError) as error:
                    errors[name] = f"Ingestion: {error}"
        rows = []
        for case in cases:
            row = {"case": case}
            rows.append(row)
            name = case["fixture"]
            if name in errors:
                row["error"] = errors[name]
                continue
            resource = resources[name]
            try:
                result, request_id, elapsed = query(args.base_url, args.tenant, resource, case["question"])
                row.update(result=result, request_id=request_id, seconds=elapsed,
                           checks=score(case, result, resource))
            except HTTPError as error:
                with error:
                    row["error"] = f"Query: HTTP {error.code} {error.reason}"
                    row["request_id"] = error.headers.get("X-Request-ID", "")
            except (OSError, ValueError, KeyError) as error:
                row["error"] = f"Query: {error}"
        summary = summarize(rows)
        json.dump({"corpus_version": corpus["version"], "summary": summary, "cases": rows},
                  output, indent=2, ensure_ascii=False)
        output.write("\n")
    print(json.dumps(summary, indent=2))
    if summary["errors"]:
        return 2
    return int(any(False in row.get("checks", {}).values() for row in rows))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--tenant", required=True)
    parser.add_argument("--resource-id", type=UUID, help="Indexed resource for CSV review mode")
    parser.add_argument("--index-timeout", type=float, default=600, help="Seconds to wait for each corpus fixture")
    parser.add_argument("input", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()

    if args.input.suffix.lower() == ".json":
        if args.resource_id is not None or not math.isfinite(args.index_timeout) or args.index_timeout <= 0:
            parser.error("JSON mode takes no --resource-id and requires a positive --index-timeout")
        return run_corpus(args)
    if args.resource_id is None:
        parser.error("--resource-id is required for CSV review mode")

    cases = load_cases(args.input)
    with args.output.open("x", encoding="utf-8-sig", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=OUTPUT_COLUMNS)
        writer.writeheader()
        for case in cases:
            writer.writerow(evaluate(case, args.base_url, args.tenant, str(args.resource_id)))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
