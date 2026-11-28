import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from urllib.parse import urlsplit


ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("ci", Path(__file__).with_name("ci.py"))
ci = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(ci)


class CIConfigurationTests(unittest.TestCase):
    def test_isolated_connections_replace_inherited_production_configuration(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            result = subprocess.run(
                ["python3", str(ROOT / "deploy/create-local-secrets.py"), "--directory", str(directory)],
                env={**os.environ, "POSTGRES_PORT": "55449", "POSTGRES_HOST_PORT": "55450"},
                capture_output=True, text=True,
            )
            self.assertEqual(result.returncode, 0)
            env, project = ci.test_environment({
                "WHATSAPP_REAL_TOKEN": "do-not-inherit",
                "DATABASE_URL": "do-not-inherit",
                "DATABASE_URL_FILE": "do-not-inherit",
                "TEST_DATABASE_ADMIN_URL": "do-not-inherit",
                "E2E_SPEC": "do-not-inherit",
                "COMPOSE_PROJECT_NAME": "unrelated",
                "AUTOMATION_ENABLED": "true",
                "DEPLOYMENT_TEST_RUN": "do-not-inherit",
                "DEPLOYMENT_FIXTURE_FILE": "do-not-inherit",
                "COMPOSE_PROFILES": "do-not-inherit",
            }, directory)
            self.assertRegex(project, r"^organizagenda_[a-f0-9]{12}$")
            self.assertEqual(env["COMPOSE_PROJECT_NAME"], project)
            self.assertNotIn("do-not-inherit", env.values())
            self.assertNotIn("WHATSAPP_REAL_TOKEN", env)
            self.assertNotIn("E2E_SPEC", env)
            self.assertEqual(env["AUTOMATION_ENABLED"], "false")
            for key, user in (("TEST_DATABASE_ADMIN_URL", "postgres"), ("TEST_DATABASE_URL", "organizagenda_app"),
                              ("TEST_MIGRATION_DATABASE_URL", "organizagenda_migrator")):
                value = urlsplit(env[key])
                self.assertEqual((value.hostname, value.port, value.username), ("127.0.0.1", 55450, user))
                self.assertNotIn(value.password, result.stdout + result.stderr)
            self.assertTrue(env["API_IMAGE"].endswith(":" + project))
            (directory / ".env").write_text("COMPOSE_PROJECT_NAME=unrelated\n")
            with self.assertRaises(RuntimeError):
                ci.test_environment({}, directory)

    def test_stages_fail_closed_without_explicit_database_opt_in(self):
        env = {key: value for key, value in os.environ.items() if not key.startswith(("TEST_", "MIGRATION_TEST_", "APP_ENV"))}
        for stage in ("database", "browser", "unknown"):
            result = subprocess.run(["sh", "scripts/verify.sh", stage], cwd=ROOT, env=env, capture_output=True)
            self.assertNotEqual(result.returncode, 0)


if __name__ == "__main__":
    unittest.main()
