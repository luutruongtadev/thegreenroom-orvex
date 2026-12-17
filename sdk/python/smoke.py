"""Run only against a disposable dev database. Leaves an immutable test deployment."""
import uuid
from orvex import Orvex


def main():
    client = Orvex("http://127.0.0.1:8788", "demo")
    process = "Smoke" + uuid.uuid4().hex[:12]
    version = client.deploy(".yaml", f"""apiVersion: orvex/v1
kind: Workflow
metadata: {{id: {process}}}
spec:
  start: Review
  steps:
    Review: {{type: human, next: Done}}
    Done: {{type: end}}""")
    assert version in client.versions(process)
    release = client.publish("dev", version, 0, "Local SDK smoke test")
    assert client.releases(process)[0]["Revision"] == release["Revision"]
    instance = client.start("dev", process, "example")
    task = next(t for t in client.tasks() if t["ID"] == instance["ID"])
    result = client.complete(task)
    if result["Status"] != "completed" or result["Version"] != version["Version"]:
        raise RuntimeError("Unexpected workflow result")
    print(process, version["Version"], result["Status"])


if __name__ == "__main__":
    main()
