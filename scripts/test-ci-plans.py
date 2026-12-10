"""Exercise the PR and full-scan selections that control which CI jobs run."""

import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


SCRIPTS = Path(__file__).resolve().parent
spec = importlib.util.spec_from_file_location("security", SCRIPTS / "ci-security-plan.py")
security = importlib.util.module_from_spec(spec)
spec.loader.exec_module(security)


class SecurityPlanTest(unittest.TestCase):
    files = list(map(Path, ["go.mod", "integration/go.mod", "tools/renderwarm/go.mod",
                            "package-lock.json", "frontend/package-lock.json"]))

    def selection(self, *paths):
        return security.plan(self.files, list(map(Path, paths)))

    def test_go_sources_select_the_nearest_module(self):
        result = self.selection("integration/new_test.go", "docs/guide.md")
        self.assertEqual([entry["module"] for entry in result["go"]], ["integration"])
        self.assertIn(("linux", "amd64", "integration_backup"), result["go"][0]["scans"])
        self.assertFalse(result["sbom"])

    def test_lockfile_selects_only_its_frontend(self):
        result = self.selection("frontend/package-lock.json")
        self.assertEqual(result, {"go": [], "npm": ["frontend"], "sbom": True})

    def test_docs_select_no_dependency_scans(self):
        self.assertEqual(self.selection("docs/example.md"), {"go": [], "npm": [], "sbom": False})

    def test_shared_dependencies_and_full_runs_cover_every_module(self):
        full = security.plan(self.files, None)
        self.assertEqual(len(full["go"]), 3)
        self.assertEqual(sum(len(m["scans"]) for m in full["go"]), 10)
        self.assertEqual(full["npm"], [".", "frontend"])
        self.assertTrue(full["sbom"])
        self.assertEqual(self.selection("go.sum")["go"], full["go"])
        self.assertEqual(self.selection(".github/workflows/security.yml"), full)


class ContainerPlanTest(unittest.TestCase):
    def test_image_bump_policy_change_and_scheduled_run(self):
        with tempfile.TemporaryDirectory() as repo:
            def git(*args):
                return subprocess.check_output(["git", *args], cwd=repo, text=True).strip()

            def write(path, content):
                path = Path(repo, path)
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(content)

            def commit():
                git("add", ".")
                git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid",
                    "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
                return git("rev-parse", "HEAD")

            def plan(base, event="pull_request"):
                output = subprocess.check_output(
                    ["bash", str(SCRIPTS / "ci-container-plan.sh")], cwd=repo, text=True,
                    env={**os.environ, "DIFF_BASE": base, "GITHUB_EVENT_NAME": event})
                result = dict(line.split("=", 1) for line in output.splitlines())
                return [i["ref"] for i in json.loads(result["images"])], result["test-image"]

            git("init", "-q")
            dockerfile = "templates/containers/mariadb/Dockerfile"
            write(dockerfile, "FROM mariadb:1\n")
            write("templates/docker-compose.yml.tmpl", "    image: adminer:1\n")
            base = commit()
            write(dockerfile, "FROM mariadb:2\n")
            bump = commit()
            self.assertEqual(plan(base), (["mariadb:2"], "false"))
            self.assertEqual(plan(bump), ([], "false"))
            self.assertEqual(plan("", "schedule"), (["adminer:1", "mariadb:2"], "true"))
            write(".github/workflows/container-security.yml", "# scanner update\n")
            policy = commit()
            self.assertEqual(plan(bump), (["adminer:1"], "false"))
            self.assertEqual(plan(bump, "push"), (["adminer:1", "mariadb:2"], "true"))
            write("containers/test-build/Dockerfile", "FROM alpine:3\n")
            commit()
            self.assertEqual(plan(policy), ([], "true"))


if __name__ == "__main__":
    unittest.main()
