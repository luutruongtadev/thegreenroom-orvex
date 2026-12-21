"""Deployment only. Use isolated embedded engines and pinned public examples."""
import csv
import hashlib
from pathlib import Path
import subprocess
import sys

root = Path(__file__).resolve().parent
folder, cp7, cp8, output = map(Path, sys.argv[1:])
groups = {"7": [], "8": []}
for i, line in enumerate((root / "models.txt").read_text().splitlines()):
    digest, source = line.split(" ", 1)
    path = folder / f"{i:03d}.bpmn"
    if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
        raise ValueError(source)
    groups["7" if source.startswith("camunda/camunda-bpm-examples/") else "8"].append(path)

with output.open("w", newline="") as f:
    writer = csv.writer(f, lineterminator="\n")
    writer.writerow(["file", "engine", "deployment", "count_or_reason"])
    for version, cp in zip(groups, [cp7, cp8]):
        files = groups[version]
        f.flush()
        run = subprocess.run(["java", "-cp", cp.read_text().strip(),
                              root / f"Deploy{version}.java", *files],
                             stdout=subprocess.PIPE, text=True, timeout=180, check=True)
        lines = [x.split(" ", 3) for x in run.stdout.splitlines() if x.startswith("DEPLOY ")]
        if [x[1] for x in lines] != [p.name for p in files]:
            raise ValueError("incomplete deployment results")
        for _, name, status, detail in lines:
            writer.writerow([name, version, status, detail.replace(str(folder / name), name)[:600]])
