"""Join the frozen smoke baseline, current smoke run and deployment evidence."""
import csv
import hashlib
import json
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from collections import Counter
from pathlib import Path

root = Path(__file__).resolve().parent
model = "{http://www.omg.org/spec/BPMN/20100524/MODEL}"


def read(path):
    with path.open(newline="") as stream:
        return list(csv.DictReader(stream))


def classify(deploy, current):
    reason = deploy["count_or_reason"]
    if deploy["deployment"] == "REJECTED":
        if current["status"] == "PASS":
            raise ValueError("possible false PASS: " + current["source"])
        if "cvc-" in reason:
            return "XML_SCHEMA"
        if "Must contain at least one executable process" in reason:
            return "NO_EXECUTABLE"
        if "connect process engine plugin" in reason:
            return "PLUGIN_REQUIRED"
        return "ENGINE_REJECTED"
    if deploy["deployment"] != "ACCEPTED" or int(reason) < 1:
        raise ValueError(deploy)
    if current["status"] == "PASS":
        return "EMPTY_PASS"
    if "missing mock for" in current["diagnostic"]:
        return "NEEDS_MOCK"
    if current["status"] == "UNSUPPORTED":
        return "FEATURE_GAP"
    return "REVIEW"


def probe(binary, path, suite):
    # A separate no-op mock experiment, never substituted for the smoke result.
    tasks = [t.attrib["id"] for t in ET.parse(path).iter(model + "serviceTask")]
    suite.write_text(json.dumps({"cases": [{"id": "stub"}], "mocks": {k: {} for k in tasks}}))
    run = subprocess.run([binary, "verify", path, path, suite], capture_output=True, timeout=15)
    data = json.loads(run.stdout)
    if (data["Status"] == "PASS") != (run.returncode == 0):
        raise ValueError(path)
    return data["Status"], " ".join(tasks), data.get("error", "")


def main(binary, folder, current, deployment, output):
    manifest = (root / "models.txt").read_text().splitlines()
    baseline = read(root.parents[1] / "docs/verify-corpus.csv")
    counts = Counter()
    with tempfile.TemporaryDirectory() as tmp, Path(output).open("w", newline="") as f:
        writer = csv.writer(f, lineterminator="\n")
        writer.writerow(["file", "source", "engine", "baseline", "deployment", "classification",
                         "empty_input", "mock_probe", "mock_tasks", "diagnostic",
                         "mock_diagnostic", "reference_detail"])
        for i, (entry, old, now, dep) in enumerate(zip(
                manifest, baseline, read(Path(current)), read(Path(deployment)), strict=True)):
            digest, source = entry.split(" ", 1)
            path = Path(folder) / f"{i:03d}.bpmn"
            if (source != old["source"] or source != now["source"] or dep["file"] != path.name
                    or dep["engine"] != ("7" if source.startswith("camunda/camunda-bpm-examples/") else "8")
                    or hashlib.sha256(path.read_bytes()).hexdigest() != digest):
                raise ValueError(source)
            category = classify(dep, now)
            status, tasks, error = "", "", ""
            if category == "NEEDS_MOCK":
                status, tasks, error = probe(binary, path, Path(tmp) / "suite.json")
            reason = dep["count_or_reason"].replace(str(path), path.name).strip()
            writer.writerow([path.name, source, dep["engine"], old["status"], dep["deployment"],
                             category, now["status"], status, tasks, now["diagnostic"], error, reason])
            if old["status"] != "PASS":
                counts[category, status] += 1
            elif category != "EMPTY_PASS":
                raise ValueError("baseline regression: " + source)
    print(counts)


if __name__ == "__main__":
    main(*sys.argv[1:])
