"""Owned HTTPS runtime and separate-project restore acceptance, with dispatch off."""

import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import ssl
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta
from urllib.parse import urlsplit, urlunsplit
import uuid
from zoneinfo import ZoneInfo

from ci import owned_project, run


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def sql(engine, container, env, statement, database="organizagenda"):
    _, output = run([engine, "exec", "-i", container, "psql", "--no-psqlrc", "-U", "postgres",
                     "-d", database, "-At", "-v", "ON_ERROR_STOP=1"], env, capture=True, input=statement)
    return output.strip()


def fingerprints(engine, container, env, database="organizagenda"):
    names = sql(engine, container, env,
                "SELECT tablename FROM pg_tables WHERE schemaname='public' ORDER BY tablename", database).splitlines()
    require(len(names) >= 24 and all(re.fullmatch(r"[a-z_]+", name) for name in names), "unexpected restore table inventory")
    values = {}
    for name in names:
        data = sql(engine, container, env,
                   f"""SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r)::text),'[]'::jsonb) FROM "{name}" r""",
                   database)
        values[name] = hashlib.sha256(data.encode()).hexdigest()
    return values


def certificate(env):
    run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
         "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1",
         "-keyout", env["TLS_KEY_FILE"], "-out", env["TLS_CERTIFICATE_FILE"]], env, capture=True)
    Path(env["TLS_KEY_FILE"]).chmod(0o600)


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, _request, _file, _code, _message, _headers, _url):
        raise RuntimeError("deployment HTTP request unexpectedly redirected")


class UnexpectedStatus(RuntimeError):
    def __init__(self, method, status, expected):
        self.status = status
        super().__init__(f"deployment HTTP {method} failed (status {status}, expected {expected})")


class Browser:
    def __init__(self, env, cookies=None):
        self.origin = env["APP_ORIGIN"]
        self.cookies = cookies if cookies is not None else http.cookiejar.CookieJar()
        self.private = []
        self.csrf = ""
        context = ssl.create_default_context(cafile=env["TLS_CERTIFICATE_FILE"])
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=context),
            urllib.request.HTTPCookieProcessor(self.cookies), NoRedirect(),
        )

    def request(self, path, body=None, *, method="GET", expected=200, origin=None, key=None):
        headers = {"Accept": "application/json"}
        if method != "GET":
            headers.update({"Origin": origin or self.origin, "X-CSRF-Token": self.csrf})
        if body is not None:
            headers["Content-Type"] = "application/json"
        if key is not None:
            headers["Idempotency-Key"] = key
        request = urllib.request.Request(self.origin + path, method=method, headers=headers,
                                         data=None if body is None else json.dumps(body).encode())
        try:
            response = self.opener.open(request, timeout=5)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            data = response.read()
            if response.status != expected:
                raise UnexpectedStatus(method, response.status, expected)
            return (json.loads(data) if data and response.headers.get_content_type() in
                    ("application/json", "application/problem+json") else data), response.headers

    def ready(self):
        deadline = time.monotonic() + 90
        while True:
            try:
                body, _ = self.request("/")
                require(b'<div id="root">' in body, "runtime did not serve the built SPA")
                return
            except (urllib.error.URLError, TimeoutError, ConnectionError):
                if time.monotonic() >= deadline:
                    raise RuntimeError("HTTPS runtime readiness timed out") from None
                time.sleep(0.5)

    def login(self, login, password):
        self.request("/api/v1/sessions", {"login": login, "password": password}, method="POST", expected=204)
        identity, _ = self.request("/api/v1/me")
        self.csrf = identity["csrf_token"]
        self.private.extend([password, self.csrf, *[cookie.value for cookie in self.cookies]])
        require(bool(self.csrf) and bool(identity["id"]), "session identity was not acknowledged")
        return identity


def service_id(engine, env, service):
    _, identifiers = run([engine, "ps", "-aq", "--filter", f"label=io.organizagenda.scope={env['COMPOSE_PROJECT_NAME']}",
                          "--filter", f"label=com.docker.compose.service={service}"], env, capture=True)
    identifiers = identifiers.split()
    require(len(identifiers) == 1 and re.fullmatch(r"[a-f0-9]{12,64}", identifiers[0]), "runtime service identity is ambiguous")
    return identifiers[0]


def runtime_ready(engine, compose, env, cookies=None):
    run([*compose, "--profile", "runtime", "up", "-d", "api", "worker", "web"], env)
    browser = Browser(env, cookies)
    browser.ready()
    for service in ("api", "worker"):
        identifier = service_id(engine, env, service)
        run([engine, "exec", identifier, "/healthcheck", service], env, capture=True)
        _, metadata = run([engine, "inspect", identifier], env, capture=True)
        info = json.loads(metadata)[0]
        require(not info["HostConfig"]["PortBindings"], "API or worker was published to the host")
        if service == "worker":
            environment = info["Config"]["Env"]
            require("AUTOMATION_ENABLED=false" in environment and
                    not any(item.startswith("WHATSAPP_") for item in environment), "worker dispatch was not isolated and paused")
    return browser


def migrate(compose, env):
    run([*compose, "--profile", "tools", "run", "--rm", "-T", "migrate"], env)


def fixture(env, directory, values, test):
    path = directory / "secrets/deployment_fixture.json"
    if not path.exists():
        descriptor = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        os.close(descriptor)
    path.write_text(json.dumps(values))
    child = {**env, "DEPLOYMENT_TEST_RUN": "1", "DEPLOYMENT_TEST_PROJECT": values["project"],
             "DEPLOYMENT_FIXTURE_FILE": str(path)}
    run(["go", "-C", "backend", "test", "./internal/deployment", "-run", "^" + test + "$", "-count=1"], child)


def seed(browser, env, directory):
    values = {"project": env["COMPOSE_PROJECT_NAME"], "login": "deployment.admin", "password": secrets.token_hex(24)}
    fixture(env, directory, values, "TestBootstrapFixture")
    identity = browser.login(values["login"], values["password"])
    require(identity["account"]["password_change_required"], "bootstrap did not require a password change")
    cookie = next(iter(browser.cookies), None)
    require(cookie is not None and cookie.secure and cookie.has_nonstandard_attr("HttpOnly") and
            cookie.get_nonstandard_attr("SameSite") == "Lax", "session cookie protections are missing")
    changed = secrets.token_hex(24)
    browser.request("/api/v1/me/password", {"current_password": values["password"], "new_password": changed},
                    method="POST", expected=204)
    browser.request("/api/v1/me", expected=401)
    identity = browser.login(values["login"], changed)
    require(not identity["account"]["password_change_required"], "password change was not durable")
    business, _ = browser.request("/api/v1/admin/businesses", {"name": "Deployment acceptance", "timezone": "America/Sao_Paulo"},
                                  method="POST", expected=201)
    workspaces, _ = browser.request("/api/v1/businesses")
    require(workspaces["items"] == [], "administration implicitly granted operational membership")
    browser.request("/api/v1/admin/memberships", {"business_id": business["id"], "account_id": identity["account"]["id"], "role": "owner"},
                    method="POST", expected=201)
    prefix = "/api/v1/businesses/" + business["id"]
    browser.request(prefix + "/clients", {"name": "Rejected origin"}, method="POST", expected=403, origin="https://unauthorized.invalid")
    customer, _ = browser.request(prefix + "/clients", {"name": "Deployment private client", "phone": "+5511999999999"},
                                  method="POST", expected=201)
    professional, _ = browser.request(prefix + "/professionals", {"name": "Deployment professional"}, method="POST", expected=201)
    service, _ = browser.request(prefix + "/services", {"name": "Deployment service", "duration_minutes": 30}, method="POST", expected=201)
    day = datetime.now(ZoneInfo("America/Sao_Paulo")).date() + timedelta(days=14)
    day += timedelta(days=(-day.weekday()) % 7)
    browser.request(prefix + f"/professionals/{professional['id']}/working-intervals",
                    {"expected_version": professional["version"], "intervals": [{"weekday": 1, "start_minute": 540, "end_minute": 1020}]},
                    method="PUT")
    appointment, _ = browser.request(prefix + "/appointments",
                                     {"client_id": customer["id"], "professional_id": professional["id"], "service_id": service["id"],
                                      "start": day.isoformat() + "T09:00:00-03:00"}, method="POST", expected=201, key=str(uuid.uuid4()))
    values.update({"business_id": business["id"], "client_id": customer["id"],
                   "appointment_id": appointment["id"], "authorizer_id": identity["account"]["id"]})
    fixture(env, directory, values, "TestUncertainDispatchFixture")
    return values, identity, changed, prefix


def verify_deployment(args, base):
    with owned_project(args, base, runtime=True) as (env, project, compose, container, directory):
        print(f"Owned deployment acceptance: {project}", flush=True)
        certificate(env)
        run([*compose, "--profile", "runtime", "--profile", "tools", "build"], env)
        migrate(compose, env)
        version = sql(args.engine, container, env, "SELECT max(version_id)::text || ':' || count(*)::text FROM goose_db_version WHERE is_applied")
        require(version == "30:31", "deployment migration inventory did not match the reviewed release")
        migrate(compose, env)
        require(sql(args.engine, container, env, "SELECT max(version_id)::text || ':' || count(*)::text FROM goose_db_version WHERE is_applied") == version,
                "repeated migration applied versions twice")
        browser = runtime_ready(args.engine, compose, env)
        values, identity, changed, prefix = seed(browser, env, directory)
        browser.request("/health/ready", expected=404)
        page, _ = browser.request(f"/businesses/{values['business_id']}/agenda")
        require(b'<div id="root">' in page, "deep link did not return the SPA")
        browser.request("/assets/absent.js", expected=404)
        run([*compose, "--profile", "runtime", "restart", "api", "worker"], env)
        browser.ready()
        deadline = time.monotonic() + 60
        while True:
            try:
                current, _ = browser.request("/api/v1/me")
                break
            except UnexpectedStatus as error:
                if error.status not in (502, 503, 504) or time.monotonic() >= deadline:
                    raise
                time.sleep(1)
        require(current["id"] == identity["id"], "session did not survive API replacement")
        customers, _ = browser.request(prefix + "/clients")
        require([item["id"] for item in customers["items"]] == [values["client_id"]], "acknowledged client or origin rejection was not durable")
        run([*compose, "--profile", "runtime", "stop", "web", "api", "worker"], env)
        expected = fingerprints(args.engine, container, env)
        require({"jobs", "message_intents", "message_attempts", "audit_events", "client_dispatch_gates"} <= expected.keys(),
                "durable dispatch restore evidence is missing")
        require(sql(args.engine, container, env, "SELECT count(*) FROM jobs WHERE status='unknown' AND prepared_attempt_id IS NOT NULL") == "1",
                "uncertain dispatch ownership was not preserved")
        require(sql(args.engine, container, env, "SELECT count(*)>0 AND coalesce(sum(attempts),0)=0 FROM jobs WHERE status='pending'") == "t",
                "paused worker claimed the due synthetic job")
        print("Frozen source data and paused dispatch ownership verified; creating the private archive.", flush=True)
        archive = directory / "secrets/restore.dump"
        with os.fdopen(os.open(archive, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "wb") as stream:
            run([args.engine, "exec", container, "pg_dump", "-U", "organizagenda_migrator", "-d", "organizagenda", "--format=custom"],
                env, capture=True, stdout_file=stream)
        require(archive.read_bytes().startswith(b"PGDMP"), "backup is not a custom PostgreSQL archive")
        checksum = hashlib.sha256(archive.read_bytes()).hexdigest()
        with archive.open("rb") as stream:
            run([args.engine, "exec", "-i", container, "pg_restore", "--list"], env, capture=True, stdin_file=stream)
        with owned_project(args, base, runtime=True) as (recovery, recovery_project, recovery_compose, recovery_container, _recovery_directory):
            require(recovery_project != project, "restore must use a separate project")
            certificate(recovery)
            for role in ("api", "worker", "web", "migrate", "admin"):
                recovery[role.upper() + "_IMAGE"] = env[role.upper() + "_IMAGE"]
            database = "organizagenda_restore_" + secrets.token_hex(8)
            run([args.engine, "exec", recovery_container, "createdb", "-U", "postgres", "--template=template0",
                 "--owner=organizagenda_migrator", database], recovery, capture=True)
            sql(args.engine, recovery_container, recovery, f'REVOKE ALL ON DATABASE "{database}" FROM PUBLIC', database)
            with archive.open("rb") as stream:
                run([args.engine, "exec", "-i", recovery_container, "pg_restore", "-U", "organizagenda_migrator",
                     "--dbname=" + database, "--exit-on-error", "--single-transaction", "--no-owner"],
                    recovery, capture=True, stdin_file=stream)
            sql(args.engine, recovery_container, recovery, f'GRANT CONNECT ON DATABASE "{database}" TO organizagenda_app', database)
            for name in ("application", "migration"):
                path = Path(recovery["SECRETS_DIR"]) / f"container_{name}_database_url"
                url = urlsplit(path.read_text().strip())
                require(url.hostname == "postgres" and url.path == "/organizagenda", "restore connection must be newly generated")
                path.write_text(urlunsplit(url._replace(path="/" + database)) + "\n")
            migrate(recovery_compose, recovery)
            require(fingerprints(args.engine, recovery_container, recovery, database) == expected, "restored tables differ from the frozen source snapshot")
            require(sql(args.engine, recovery_container, recovery,
                        "SELECT has_schema_privilege('organizagenda_app','public','CREATE')", database) == "f",
                    "restore escalated application DDL privileges")
            restored = runtime_ready(args.engine, recovery_compose, recovery, browser.cookies)
            restored_identity, _ = restored.request("/api/v1/me")
            require(restored_identity["id"] == identity["id"], "restored durable session was not recognized")
            restored.csrf = restored_identity["csrf_token"]
            restored_customers, _ = restored.request(prefix + "/clients")
            require(restored_customers == customers, "restored business relationships differ")
            time.sleep(2)
            after = fingerprints(args.engine, recovery_container, recovery, database)
            critical = {"jobs", "message_attempts", "message_intents", "appointments", "audit_events", "client_dispatch_gates"}
            require(all(after[name] == expected[name] for name in critical), "restored paused runtime changed durable effects")
            restored.request("/api/v1/sessions/current", method="DELETE", expected=204)
            restored.request("/api/v1/me", expected=401)
            require(fingerprints(args.engine, container, env) == expected, "restore modified the source database")
            require(hashlib.sha256(archive.read_bytes()).hexdigest() == checksum, "archive checksum changed during restore")
            print("Separate-project restore, session, role boundaries and paused durable ownership verified.", flush=True)
        for service in ("api", "worker", "web"):
            _, logs = run([args.engine, "logs", service_id(args.engine, env, service)], env, capture=True)
            protected = [values["password"], changed, *browser.private]
            require(not any(value and value in logs for value in protected), "runtime log contains private authentication material")
        print("HTTPS topology, repeated migration, restart durability and isolated restore acceptance passed.", flush=True)
