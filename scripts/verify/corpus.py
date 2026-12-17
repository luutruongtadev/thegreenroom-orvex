"""Reproduce a cold CLI smoke run without deploying third-party code."""
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
from collections import Counter
import csv, hashlib, json, subprocess, sys, time

binary, folder, report = sys.argv[1:]
folder = Path(folder)
folder.mkdir(parents=True, exist_ok=True)
suite = folder / "smoke.json"
suite.write_text('{"cases":[{"id":"empty-input"}]}')
counts = Counter()
with open(report, "w", newline="") as dest:
    rows = csv.writer(dest, lineterminator="\n")
    rows.writerow(["source","status","elapsed_ms","diagnostic"])
    for i, line in enumerate(Path(__file__).with_name("models.txt").read_text().splitlines()):
        digest, source = line.split(" ", 1)
        file = folder / ("%03d.bpmn" % i)
        if not file.exists():
            file.write_bytes(urlopen("https://raw.githubusercontent.com/"+quote(source),timeout=30).read())
        if hashlib.sha256(file.read_bytes()).hexdigest()!=digest:
            raise ValueError(source)
        start=time.perf_counter()
        proc=subprocess.run([binary,"verify",file,file,suite],capture_output=True,timeout=15)
        ms=round(1000*(time.perf_counter()-start),2)
        result=json.loads(proc.stdout)
        status=result["Status"]
        if (status=="PASS")!=(proc.returncode==0):
            raise ValueError(source)
        counts[status]+=1
        rows.writerow([source,status,ms,result.get("error","")])
print(counts)
