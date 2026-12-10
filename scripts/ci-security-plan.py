"""Select PR and push scans from the changed paths. An absent base requests a full audit."""

import json
import os
import subprocess
from pathlib import Path


# The plain Linux scan covers each module. These configurations include code
# that the default build excludes.
EXTRA_SCANS = {
    ".": [
        ("linux", "amd64", "integration,lighthouse,multiapp,verifiercalibration"),
        ("linux", "amd64", "watcherstress"),
        ("linux", "amd64", "wireinject"),
        ("darwin", "arm64", ""),
        ("windows", "amd64", ""),
    ],
    "integration": [
        ("linux", "amd64", "integration_backup"),
        ("linux", "amd64", "integration_generator"),
    ],
}
SHARED = {
    ".github/workflows/security.yml",
    ".github/govulncheck-exceptions.json",
    "internal/coredeps/modules.go",
    "scripts/generate-renderwarm.sh",
    "scripts/ci-security-plan.py",
    "scripts/check-vulnerabilities.sh",
}


def git_paths(*args):
    data = subprocess.check_output(["git", *args, "-z"])
    return [Path(os.fsdecode(path)) for path in data.split(b"\0") if path]


def plan(files, changed):
    modules = {f.parent for f in files if f.name == "go.mod"}
    lockfiles = {f for f in files if f.name == "package-lock.json"}
    full = changed is None
    paths = set(changed or ())
    shared = full or any(str(p) in SHARED or p.name in {"go.mod", "go.sum"} for p in paths)
    affected = set()
    for path in paths:
        if path.suffix == ".go":
            owner = next((parent for parent in path.parents if parent in modules), None)
            if owner is not None:
                affected.add(owner)

    go = []
    for module in sorted(modules if shared else affected):
        scans = [("linux", "amd64", "")]
        scans.extend(EXTRA_SCANS.get(str(module), []))
        go.append({"module": str(module), "scans": scans})
    all_npm = full or bool(paths & {Path(".github/workflows/security.yml"), Path("scripts/ci-security-plan.py")})
    npm = sorted(str(f.parent) for f in lockfiles
                 if all_npm or f in paths or f.with_name("package.json") in paths)
    sbom = shared or any(p.name in {"package.json", "package-lock.json"} for p in paths)
    return {"go": go, "npm": npm, "sbom": sbom}


if __name__ == "__main__":
    base = os.environ.get("DIFF_BASE")
    changed = git_paths("diff", "--no-renames", "--name-only", base, "HEAD") if base and base.strip("0") else None
    for key, value in plan(git_paths("ls-files", "--cached"), changed).items():
        print(f"{key}={json.dumps(value, separators=(',', ':'))}")
