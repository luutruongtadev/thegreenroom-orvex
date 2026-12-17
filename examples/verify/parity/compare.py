"""Run in this directory with an Orvex binary and two Maven classpath files."""
from pathlib import Path
import hashlib, json, subprocess, sys, tempfile

binary, cp7, cp8 = sys.argv[1:4]
def reference(engine, cp):
    files=[]
    if len(sys.argv)>4:
        manifest=Path("../../../scripts/verify/models.txt").read_text().splitlines()
        for i in ([10,15,16,20,27,39,46,47,48,52,53] if engine=="7" else [56,57,60,61,62,78,88,132,143,145,146,149,152,153]):
            model=Path(sys.argv[4])/f"{i:03}.bpmn"
            if hashlib.sha256(model.read_bytes()).hexdigest()!=manifest[i].split()[0]:
                raise ValueError(model)
            files.append(str(model))
    result = subprocess.run(["java", "-cp", Path(cp).read_text().strip(),
        "Compare"+engine+".java",*files], text=True, stdout=subprocess.PIPE, timeout=120, check=True)
    rows = {}
    for line in result.stdout.splitlines():
        if line.startswith("TRACE "):
            _, amount, path, tier, delay, ended = line.split()
            rows[int(amount)] = [path.split(","), json.loads(tier), int(delay), json.loads(ended)]
    public={line.split()[1]:line.split()[2:] for line in result.stdout.splitlines() if line.startswith("PUBLIC ")}
    with tempfile.TemporaryDirectory() as tmp:
        suite=Path(tmp)/"empty.json"
        suite.write_text('{"cases":[{"id":"empty-input"}]}')
        multi = f"multi{engine}.bpmn"
        inputs = {"types": {"reviewers": "array"},
                  "cases": [{"id": "multi", "variables": {"reviewers": ["Ana", "Bob", "Chi"]},
                             "assert": ["nodeExecCount('Review') == 3", "endedAt('Done')"]}],
                  "mocks": {"review": {}}}
        suite.write_text(json.dumps(inputs))
        trace = json.loads(subprocess.check_output([binary, "verify", multi, multi, suite]))["Cases"][0]["After"]
        values = ",".join(str(visit["Input"]["reviewer"]) for visit in trace["TaskVisits"])
        if engine == "7" and ",".join(e["Assignee"] for e in trace["Executions"] if e["Step"] == "Review") != values:
            raise SystemExit("Multi-instance assignee mismatch")
        if f"MULTI {values} true" not in result.stdout.splitlines():
            raise SystemExit(f"Multi-instance mismatch for Camunda {engine}: {values}")
        print(f"Matched Camunda {engine} multi-instance: {values}")
        for file in files:
            if Path(file).name=="146.bpmn":
                rejected=subprocess.run([binary,"verify",file,file,suite],capture_output=True)
                if public["146.bpmn"]!=["REJECTED"] or rejected.returncode!=2 or b"stroke" not in rejected.stderr:
                    raise SystemExit("Invalid BPMNPlane incorrectly accepted")
                print("Both rejected invalid diagram")
                continue
            workers = {"057.bpmn":["benchmark-task"], "061.bpmn":["benchmark-task"],
                       "152.bpmn":["task"], "153.bpmn":["collect-money","fetch-items","ship-parcel"]}
            mocks = {k:{} for k in workers.get(Path(file).name, [])}
            suite.write_text(json.dumps({"cases":[{"id":"empty-input"}], "mocks":mocks}))
            candidate=json.loads(subprocess.check_output([binary,"verify",file,file,suite]))["Cases"][0]["After"]
            ended = (not candidate["Waiting"] and not candidate.get("Incident")
                     and candidate["Executions"][-1]["Kind"] == "endEvent")
            expected=[",".join(candidate["Path"]),str(candidate["Now"]),json.dumps(ended)]
            if engine == "7":
                expected.append(",".join(step["Assignee"] or "-" for step in candidate["Executions"]
                                         if step["Kind"] == "userTask"))
            actual=public[Path(file).name]
            if expected!=actual:
                raise SystemExit(f"Mismatch {file}: {expected} vs {actual}")
            print("Matched",Path(file).name,actual)
    return rows

report=json.loads(subprocess.check_output([binary,"verify","order.bpmn","order.bpmn","suite.json","tier.dmn"]))
rows={}
for case in report["Cases"]:
    t=case["After"]
    rows[t["Variables"]["amount"]]=[t["Path"],t["Variables"]["tierResult"],t["Now"],
        not t["Waiting"] and not t.get("Incident") and t["Path"][-1] in ["Immediate","Delayed"]]
if set(rows)!={99,100,101}:
    raise SystemExit("incomplete Orvex run")
for engine,cp in [("7",cp7),("8",cp8)]:
    observed=reference(engine,cp)
    print("Camunda",engine,observed)
    if observed!=rows:
        raise SystemExit(f"FAIL: Orvex {rows}")
print("PASS: paths, tier results, elapsed seconds and completion")
