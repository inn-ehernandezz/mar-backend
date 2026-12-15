#!/usr/bin/env python3
"""Replay a document's results.csv and capture evidence for manual review."""

import argparse
import csv
import json
import time
from pathlib import Path
from urllib.request import Request, urlopen
from uuid import UUID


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


def evaluate(case: dict[str, str], base_url: str, tenant: str, resource_id: str) -> dict:
    request = Request(
        base_url.rstrip("/") + "/v1/queries",
        data=json.dumps({"query": case["Question"], "resource_id": resource_id}).encode(),
        headers={"Content-Type": "application/json", "X-Tenant-ID": tenant},
    )
    start = time.monotonic()
    with urlopen(request, timeout=90) as response:
        result = json.load(response)
        request_id = response.headers.get("X-Request-ID", "")
    elapsed = time.monotonic() - start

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


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-url", required=True)
    parser.add_argument("--tenant", required=True)
    parser.add_argument("--resource-id", type=UUID, required=True)
    parser.add_argument("input", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()

    cases = load_cases(args.input)
    with args.output.open("x", encoding="utf-8-sig", newline="") as stream:
        writer = csv.DictWriter(stream, fieldnames=OUTPUT_COLUMNS)
        writer.writeheader()
        for case in cases:
            writer.writerow(evaluate(case, args.base_url, args.tenant, str(args.resource_id)))


if __name__ == "__main__":
    main()
