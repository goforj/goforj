"""Run the generated App against disposable loopback PostgreSQL and Redis services."""

import hashlib
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from contextlib import ExitStack

FIXTURES = Path(__file__).resolve().parent
MODULE = "example.com/dispatch"


def edit(project, path, before, after):
    target = project / path
    text = target.read_text()
    if text.count(before) != 1:
        raise ValueError(f"Unexpected source in {path}: {before}")
    target.write_text(text.replace(before, after))


def customize(project):
    reports = project / "internal/reports"
    reports.mkdir()
    shutil.copyfile(FIXTURES / "dispatch.go.txt", reports / "reports.go")
    shutil.copyfile(FIXTURES / "dispatch_test.go.txt", project / "internal/testing/app/dispatch_test.go")
    for path in ("app/routes.go", "app/wire/inject_http_controllers_app.go", "app/wire/inject_jobs_app.go"):
        edit(project, path, "import (", f'import (\n"{MODULE}/internal/reports"')
    edit(project, "app/routes.go", "helloController *hello.Controller,", "helloController *hello.Controller,\nreportsController *reports.Controller,")
    edit(project, "app/routes.go", "declared.Mount(helloController.Routes())",
         "declared.Mount(helloController.Routes())\ndeclared.Mount(reportsController.Routes())")
    edit(project, "app/authorization_http.go", '"GET /api/v1/hello": grants.Authenticated(),',
         '"GET /api/v1/hello": grants.Require("report:publish"),')
    edit(project, "app/authorization_http.go", "rules := grants.Rules{",
         'rules := grants.Rules{\n"POST /api/v1/reports": grants.Require("report:publish"),')
    edit(project, "app/wire/inject_http_controllers_app.go", "hello.NewController,", "hello.NewController,\nreports.NewController,")
    jobs = "app/wire/inject_jobs_app.go"
    edit(project, jobs, "import (", f'import (\n"{MODULE}/internal/resources/database"\n"github.com/goforj/authz/rbac"')
    edit(project, jobs, "queueManager *queues.Manager,", "queueManager *queues.Manager,\nroles *rbac.Store,\ndb *database.Connections,")
    edit(project, jobs, "jobs.HelloJob.Register(queueManager, jobs.HandleHello)",
         "jobs.HelloJob.Register(queueManager, jobs.HandleHello)\nreports.Register(queueManager, roles, db)")


def sources(project):
    return {path.relative_to(project): hashlib.sha256(path.read_bytes()).digest()
            for path in project.rglob("*.go") if ".git" not in path.parts}


def service(stack, image, port, options, arguments, ready, env):
    container = subprocess.check_output(
        ["docker", "run", "--rm", "--pull=never", "-d", "-p", f"127.0.0.1::{port}", *options, image, *arguments],
        env=env, text=True).strip()
    stack.callback(subprocess.run, ["docker", "stop", container], stdout=subprocess.DEVNULL, check=True)
    if image == "redis:7-alpine":
        env["GOFORJ_TEST_DISPATCH_REDIS"] = container
    address = subprocess.check_output(["docker", "port", container, f"{port}/tcp"], text=True).strip()
    for _ in range(100):
        if subprocess.run(["docker", "exec", container, *ready], capture_output=True).returncode == 0:
            return address.rsplit(":", 1)[1]
        time.sleep(0.1)
    raise RuntimeError(f"{image} did not start")


def main():
    cli = str(Path(sys.argv[1]).resolve())
    password, login = secrets.token_hex(24), secrets.token_hex(32)
    env = dict(os.environ, GOWORK="off", APP_ENV="local", DB_DRIVER="postgres", DB_DSN="",
               DB_HOST="127.0.0.1", DB_USERNAME="desk", DB_DATABASE="desk", DB_PASSWORD=password,
               REDIS_HOST="127.0.0.1", REDIS_PASSWORD="", QUEUE_DRIVER="redis", QUEUE_WORKERS="1",
               CACHE_DRIVER="redis", CACHE_SESSIONS_DRIVER="memory", AUTH_BOOTSTRAP_USERNAME="dispatcher",
               AUTH_BOOTSTRAP_EMAIL="dispatcher@example.test", AUTH_BOOTSTRAP_PASSWORD=login)
    with ExitStack() as stack:
        project = Path(stack.enter_context(tempfile.TemporaryDirectory(dir="/tmp", prefix="forj-dispatch-")))

        def run(*cmd):
            print(*cmd, flush=True)
            result = subprocess.run(cmd, env=env, cwd=project, capture_output=True, text=True, timeout=300)
            output = (result.stdout + result.stderr).replace(password, "[redacted]").replace(login, "[redacted]")
            if result.returncode:
                print(output)
                raise SystemExit(result.returncode)
            return output

        run(cli, "new", "--no-interaction", "--name", "Dispatch", "--module", MODULE, "--path", str(project),
            "--components", "cli,web_api,auth,authorization,rbac,cache,jobs,mail,database_postgres",
            "--atlas", "skip", "--no-global")
        customize(project)
        run("gofmt", "-w", "app/routes.go", "app/authorization_http.go", "app/wire/inject_jobs_app.go",
            "app/wire/inject_http_controllers_app.go")
        run(cli, "render")
        before = sources(project)
        run(cli, "render")
        if before != sources(project):
            raise RuntimeError("Second render changed Go sources")
        modules = run("go", "list", "-mod=readonly", "-m", "-f", "{{.Path}} {{.Version}} {{if .Replace}}replaced{{end}}", "all")
        if " replaced" in modules:
            raise RuntimeError("Expected published dependencies without replacements")
        for line in modules.splitlines():
            if line.startswith(("github.com/goforj/auth", "goforj.dev/orm ", "goforj.dev ", "goforj.dev/queue ", "goforj.dev/cache ")):
                print(line, flush=True)
        run("go", "build", "-race", "-mod=readonly", "-o", "dispatch", "./cmd/app")
        env["DB_PORT"] = service(stack, "postgres:16-alpine", 5432,
                                 ["--tmpfs", "/var/lib/postgresql/data:rw,size=1g", "-e", "POSTGRES_USER=desk",
                                  "-e", "POSTGRES_DB=desk", "-e", "POSTGRES_PASSWORD"], [],
                                 ["pg_isready", "-h", "127.0.0.1", "-U", "desk"], dict(env, POSTGRES_PASSWORD=password))
        env["REDIS_PORT"] = service(stack, "redis:7-alpine", 6379, [], ["--save", "", "--appendonly", "no"],
                                    ["redis-cli", "ping"], env)
        with socket.socket() as listener:
            listener.bind(("127.0.0.1", 0))
            env["API_HTTP_PORT"] = str(listener.getsockname()[1])
        env.update(GOFORJ_TEST_DISPATCH="1", GOFORJ_TEST_DISPATCH_ROOT=str(project),
                   GOFORJ_TEST_DISPATCH_DSN=f"postgres://desk:{password}@127.0.0.1:{env['DB_PORT']}/desk?sslmode=disable")
        run(cli, "migrate")
        run("./dispatch", "auth:bootstrap")
        output = run("go", "test", "-mod=readonly", "-race", "-count=1", "-v",
                     "-run", "^TestDistributedAuthorization$", "./internal/testing/app")
        print(output)


if __name__ == "__main__":
    main()
