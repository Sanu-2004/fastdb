"""Verify the workflow wiring independently of any single hosted run."""

from pathlib import Path

import yaml


ROOT = Path(__file__).resolve().parents[1]
workflow = yaml.load((ROOT / ".github/workflows/native.yml").read_text(), Loader=yaml.BaseLoader)
jobs = workflow["jobs"]


def runs(job):
    return "\n".join(step.get("run", "") for step in jobs[job]["steps"])


assert {"pull_request", "push", "schedule", "workflow_dispatch"} <= workflow["on"].keys()
assert workflow["permissions"] == {"contents": "read"}
matrix = jobs["build"]["strategy"]["matrix"]
assert set(matrix["compiler"]) == {"gcc-13", "clang-18"}
assert set(matrix["build_type"]) == {"Debug", "Release"}
assert set(matrix["codecs"]) == {"ON", "OFF"}
assert set(jobs["sanitizers"]["strategy"]["matrix"]["sanitizer"]) == {"address", "thread"}
for label in ("recovery", "fault"):
    assert f"-L {label}" in runs("build")
assert "make test-baseline" in runs("build")
assert "-L concurrency" in runs("sanitizers")
assert "studio-browser" in runs("integration")
assert "compose_smoke.mjs" in runs("integration")
assert set(jobs["package"]["needs"]) == {"build", "sanitizers", "integration", "stress", "fuzz"}
for job in ("stress", "fuzz"):
    assert "schedule" in jobs[job]["if"] and "workflow_dispatch" in jobs[job]["if"]
assert "fastdb_lsm_stress --release" in runs("stress")
assert "--network none --tmpfs /tmp:rw,exec,size=512m" in runs("stress")
assert "400000" in runs("stress")
assert "fastdb_format_fuzz" in runs("fuzz")
assert "FuzzDocumentInputs" in runs("fuzz") and "FuzzKVScanRequestJSON" in runs("fuzz")
assert "package-release.sh" in runs("package")
assert "release_artifacts.py" in runs("package")
assert "npm-cli.js run lint" in (ROOT / "Dockerfile").read_text()
for job in jobs.values():
    assert "timeout-minutes" in job
    for step in job["steps"]:
        if "uses" in step:
            action, revision = step["uses"].split("@")
            assert action.startswith("actions/")
            assert len(revision) == 40 and all(c in "0123456789abcdef" for c in revision)
            if action == "actions/checkout":
                assert step["with"]["persist-credentials"] == "false"
            if action == "actions/upload-artifact":
                assert "FASTDB_ARTIFACT_UPLOAD" in step["if"]
                assert "hashFiles('LICENSE')" in step["if"]
                assert step["with"]["if-no-files-found"] == "error"
print("PASS CI compiler, sanitizer, integration, scheduled and packaging wiring")
