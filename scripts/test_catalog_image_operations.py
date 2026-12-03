import base64
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
OPERATIONS = ROOT / "scripts/catalog_image_operations.sh"
WORKFLOW = ROOT / ".github/workflows/catalog-image-index.yml"

DOCKER = """#!/usr/bin/env python3
import json, os, sys
from pathlib import Path

args = sys.argv[1:]
with Path("calls").open("a") as trace:
    print(" ".join(args), file=trace)
enabled = "CATALOG_IMAGE_ENCODER_URL=" in Path(".env").read_text()
revision = "a" * 40
if "/app/catalog-image-sync" in args:
    if "--query-vector-stdin" in args:
        vector = json.load(sys.stdin)
        assert vector == [0.125] * 512
        print(json.dumps([{"ParentCode": os.environ.get("TEST_MATCH", "MODEL-A"), "SKU": "SKU-A"}]))
    else:
        print(json.dumps({"tenant_id": "tenant-a", "sources": int(os.environ.get("TEST_SOURCES", "2")),
                          "remaining": int(os.environ.get("TEST_REMAINING", "0")),
                          "stale": 0, "failed": 0}))
elif any("8080/health" in arg for arg in args):
    print(json.dumps({"status": "ok", "version": revision}))
elif any("8765/health" in arg for arg in args):
    sys.exit(not enabled)
elif args[:3] == ["exec", "cqa-personal-zalo-gateway", "node"]:
    if enabled and os.environ.get("TEST_FAIL_GATEWAY"):
        print("[false, 0, 1]")
    else:
        print("[true, 1, 1]")
elif "up" in args and os.environ.get("TEST_FAIL_ROLLBACK") and not enabled:
    sys.exit(1)
"""


class CatalogImageOperationsTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.workdir = Path(temporary.name)
        backup = self.workdir / "backups"
        backup.mkdir()
        self.script = self.workdir / "operations.sh"
        self.script.write_text(OPERATIONS.read_text().replace("/home/karien/cqa-backups", str(backup)))
        self.original = "DB_HOST=db\nOTHER=value\n"
        (self.workdir / ".env").write_text(self.original)
        for name, script in {
            "docker": DOCKER,
            "curl": '#!/bin/sh\necho \'{"status":"ok","version":"' + "a" * 40 + '"}\'\n',
            "flock": "#!/bin/sh\nexit 0\n",
            "sleep": "#!/bin/sh\nexit 0\n",
        }.items():
            command = self.workdir / name
            command.write_text(script)
            command.chmod(0o755)

    def run_operation(self, operation, **environment):
        vector = base64.b64encode(json.dumps([0.125] * 512).encode())
        return subprocess.run(
            ["bash", str(self.script), operation, "tenant-slug", "MODEL-A", "a" * 40],
            cwd=self.workdir,
            input=vector,
            env={**os.environ, "PATH": str(self.workdir) + os.pathsep + os.environ["PATH"], **environment},
            capture_output=True,
            timeout=30,
        )

    def test_enable_verifies_catalog_and_restarts_both_services(self):
        result = self.run_operation("enable")
        self.assertEqual(result.returncode, 0, result.stderr)
        settings = (self.workdir / ".env").read_text()
        self.assertIn("CATALOG_IMAGE_TENANT_ID=tenant-a\n", settings)
        self.assertIn("ASTRA_DB_CATALOG_IMAGE_COLLECTION=catalog_images_v1\n", settings)
        calls = (self.workdir / "calls").read_text()
        self.assertLess(calls.index("--verify"), calls.index("--query-vector-stdin"))
        self.assertLess(calls.index("--query-vector-stdin"), calls.index(" up -d "))
        self.assertIn("app personal-zalo-gateway", calls)
        self.assertIn("/ready", calls)

    def test_incomplete_catalog_cannot_enable(self):
        result = self.run_operation("enable", TEST_REMAINING="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"at least 95% coverage", result.stderr)
        self.assertEqual((self.workdir / ".env").read_text(), self.original)
        self.assertNotIn(" up -d ", (self.workdir / "calls").read_text())

    def test_bounded_missing_images_require_the_reference_line(self):
        result = self.run_operation("enable", TEST_REMAINING="5", TEST_SOURCES="100")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(b"Catalog coverage: 95/100", result.stdout)
        self.assertIn("--query-vector-stdin", (self.workdir / "calls").read_text())

    def test_wrong_reference_line_cannot_enable_even_with_full_coverage(self):
        result = self.run_operation("enable", TEST_MATCH="MODEL-B")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"did not identify the expected catalog line", result.stderr)
        self.assertEqual((self.workdir / ".env").read_text(), self.original)

    def test_failed_gateway_activation_restores_original_settings(self):
        result = self.run_operation("enable", TEST_FAIL_GATEWAY="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"Previous catalog configuration and service health restored", result.stderr)
        self.assertEqual((self.workdir / ".env").read_text(), self.original)
        self.assertEqual(list((self.workdir / "backups").glob(".catalog-image-env.*")), [])

    def test_keeps_private_backup_when_recovery_fails(self):
        result = self.run_operation("enable", TEST_FAIL_GATEWAY="1", TEST_FAIL_ROLLBACK="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn(b"Could not verify configuration rollback", result.stderr)
        backups = list((self.workdir / "backups").glob(".catalog-image-env.*"))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_text(), self.original)

    def test_workflow_uses_main_and_the_exact_deployed_revision(self):
        source = WORKFLOW.read_text()
        self.assertIn("if: github.ref == 'refs/heads/main'", source)
        self.assertIn('test \\"\\$(git rev-parse HEAD)\\" = \'$DEPLOYED_SHA\'', source)
        self.assertIn('git merge-base --is-ancestor "$DEPLOYED_SHA" "$TARGET_SHA"', source)
        self.assertIn("StrictHostKeyChecking=yes", source)
        self.assertNotIn("/send", OPERATIONS.read_text())

    def test_query_validation_handles_production_sized_input(self):
        source = WORKFLOW.read_text()
        start = source.index("if [[ ${#QUERY_VECTOR}")
        checks = source[start:source.index("fi", source.index("exit 1", start)) + 2]
        for vector, valid in [("A" * 11000, True), ("A" * 20001, False), ("A" * 1500 + "!", False), ("AAAA", False)]:
            result = subprocess.run(
                ["bash", "-ec", "QUERY_VECTOR=$1\n" + checks, "fixture", vector],
                capture_output=True,
                timeout=3,
            )
            self.assertEqual(result.returncode == 0, valid, result.stderr)


if __name__ == "__main__":
    unittest.main()
