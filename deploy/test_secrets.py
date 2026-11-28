import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from urllib.parse import urlsplit


SCRIPT = Path(__file__).with_name("create-local-secrets.py")


class SecretGenerationTests(unittest.TestCase):
    def run_generator(self, root, *args):
        return subprocess.run(
            ["python3", str(SCRIPT), "--directory", str(root), *args],
            env={**os.environ, "POSTGRES_PORT": "55449"},
            capture_output=True, text=True,
        )

    def test_isolated_urls_and_no_overwrite(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            result = self.run_generator(root)
            self.assertEqual(result.returncode, 0, result.stderr)
            files = {path.name: path.read_bytes() for path in (root / "secrets").iterdir()}
            for name in ("migration", "application"):
                container = urlsplit(files[f"container_{name}_database_url"].decode().strip())
                host = urlsplit(files[f"{name}_database_url"].decode().strip())
                self.assertEqual(container.hostname, "postgres")
                self.assertEqual(container.port, 5432)
                self.assertEqual(host.hostname, "127.0.0.1")
                self.assertEqual(host.port, 55449)
                self.assertEqual(container.password, host.password)
                self.assertNotIn(container.password, result.stdout + result.stderr)
            for path in (root / "secrets").iterdir():
                self.assertEqual(path.stat().st_mode & 0o077, 0)
            self.assertNotEqual(self.run_generator(root).returncode, 0)
            self.assertEqual(files, {path.name: path.read_bytes() for path in (root / "secrets").iterdir()})
            for name in ("migration", "application"):
                (root / "secrets" / f"container_{name}_database_url").unlink()
            config = (root / ".env").read_bytes()
            self.assertEqual(self.run_generator(root, "--runtime-only").returncode, 0)
            self.assertEqual(config, (root / ".env").read_bytes())
            self.assertEqual(files, {path.name: path.read_bytes() for path in (root / "secrets").iterdir()})
            self.assertNotEqual(self.run_generator(root, "--runtime-only").returncode, 0)

    def test_missing_private_passwords_fail_explicitly(self):
        with tempfile.TemporaryDirectory() as directory:
            result = self.run_generator(Path(directory), "--runtime-only")
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("must be regular and private", result.stderr)
            self.assertFalse(any((Path(directory) / "secrets").iterdir()))


if __name__ == "__main__":
    unittest.main()
