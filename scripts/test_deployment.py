import hashlib
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import ci
import deployment


class DeploymentHelpersTests(unittest.TestCase):
    def test_binary_archive_transport_does_not_decode_or_print_payload(self):
        body = b"PGDMP\x00\xff\x80synthetic-archive"
        with tempfile.TemporaryDirectory() as temporary:
            source = Path(temporary) / "source"
            target = Path(temporary) / "target"
            source.write_bytes(body)
            with source.open("rb") as input_stream, target.open("wb") as output_stream:
                status, output = ci.run(
                    [sys.executable, "-c", "import sys; sys.stdout.buffer.write(sys.stdin.buffer.read())"],
                    dict(os.environ), capture=True, stdin_file=input_stream, stdout_file=output_stream,
                )
            self.assertEqual(status, 0)
            self.assertIsNone(output)
            self.assertEqual(target.read_bytes(), body)

    def test_failed_commands_do_not_include_private_input_in_errors(self):
        with self.assertRaises(RuntimeError) as failure:
            ci.run([sys.executable, "-c", "import sys; sys.stdin.read(); sys.exit(7)"],
                   dict(os.environ), capture=True, input="private-input-sentinel")
        self.assertIn("exit 7", str(failure.exception))
        self.assertNotIn("private-input-sentinel", str(failure.exception))

    def test_fingerprints_compare_content_without_returning_private_rows(self):
        names = ["table_" + chr(97 + index) for index in range(24)]
        body = '[{"private":"synthetic-private-row"}]'
        with patch.object(deployment, "sql", side_effect=["\n".join(names)] + [body] * len(names)):
            result = deployment.fingerprints("docker", "owned", {}, "restored")
        self.assertEqual(result, {name: hashlib.sha256(body.encode()).hexdigest() for name in names})
        self.assertNotIn("synthetic-private-row", str(result))

    def test_invalid_table_inventory_fails_before_interpolating_identifiers(self):
        with patch.object(deployment, "sql", return_value="unsafe;identifier") as query:
            with self.assertRaises(RuntimeError):
                deployment.fingerprints("docker", "owned", {})
        self.assertEqual(query.call_count, 1)

    def test_http_redirects_are_not_followed_to_another_origin(self):
        with self.assertRaises(RuntimeError):
            deployment.NoRedirect().redirect_request(None, None, 302, "", None, "https://unauthorized.invalid")


if __name__ == "__main__":
    unittest.main()
