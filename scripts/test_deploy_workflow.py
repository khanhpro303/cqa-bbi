import gzip
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
WORKFLOW = ROOT / ".github" / "workflows" / "deploy.yml"
ROLLOUT = ROOT / "scripts" / "deploy_vps_images.sh"


class DeployWorkflowTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.workflow = WORKFLOW.read_text()
        cls.rollout = ROLLOUT.read_text()

    def test_only_main_can_reach_the_deploy_job(self):
        self.assertIn("branches:\n      - main", self.workflow)
        self.assertIn("workflow_dispatch:", self.workflow)
        self.assertRegex(
            self.workflow,
            r"(?m)^  deploy:\n    if: github\.ref == 'refs/heads/main'\n    needs: verify$",
        )

    def test_builds_exact_sha_images_before_ssh_credentials_are_exposed(self):
        build_start = self.workflow.index("- name: Build production images on GitHub Actions")
        deploy_start = self.workflow.index("- name: Stage images and deploy the exact main revision")
        build_step = self.workflow[build_start:deploy_start]
        deploy_step = self.workflow[deploy_start:]

        self.assertNotIn("secrets.", build_step)
        self.assertEqual(build_step.count("--platform linux/amd64"), 3)
        self.assertEqual(build_step.count("org.opencontainers.image.revision=$TARGET_SHA"), 3)
        for image in ("cqa-app", "cqa-nginx", "cqa-personal-zalo-gateway"):
            self.assertIn('"{}:ci-$TARGET_SHA"'.format(image), build_step)
        self.assertIn("VPS_KEY: ${{ secrets.VPS_SSH_KEY }}", deploy_step)

    def test_transfer_is_checksum_verified_and_host_key_pinned(self):
        self.assertIn("sha256sum images.tar.gz > SHA256SUMS", self.workflow)
        self.assertIn("sha256sum --check --strict SHA256SUMS", self.workflow)
        self.assertIn("StrictHostKeyChecking=yes", self.workflow)
        self.assertIn("HostKeyAlias=cqa-vps-deployment", self.workflow)
        self.assertIn("cqa-vps-deployment ssh-ed25519 ", self.workflow)
        self.assertNotIn("ssh-keyscan", self.workflow)
        self.assertIn(
            "SHA256:RBKTIUlSdGXAXXTXwFfui52CWuYadrjGCgW4eL1aLkg",
            self.workflow,
        )
        self.assertNotIn("actions/upload-artifact", self.workflow)
        self.assertNotIn("docker/login-action", self.workflow)

    def test_catalog_encoder_is_local_and_ready_before_rollout_can_succeed(self):
        build_start = self.workflow.index("- name: Build production images on GitHub Actions")
        deploy_start = self.workflow.index("- name: Stage images and deploy the exact main revision")
        build_step = self.workflow[build_start:deploy_start]
        self.assertIn("--network none --user node --entrypoint /opt/catalog-encoder/bin/python", build_step)
        self.assertIn("< scripts/smoke_catalog_image_encoder.py", build_step)
        self.assertIn('if [ -n "$CATALOG_IMAGE_ENCODER_URL" ]; then', self.rollout)
        self.assertIn("http://127.0.0.1:8765/health", self.rollout)
        self.assertLess(
            self.rollout.index("catalog_encoder_health; then"),
            self.rollout.index('test "$healthy" = 1'),
        )

    def test_vps_rollout_uses_the_versioned_repo_script(self):
        self.assertIn(
            '"bash -s -- \'$TARGET_SHA\' \'$GITHUB_RUN_ID\' \'$stage\' \'$image_bytes\'" '
            "< scripts/deploy_vps_images.sh",
            self.workflow,
        )
        self.assertNotIn("/home/karien/cqa-personal-zalo/deploy.sh", self.workflow)

    def test_deploy_workflow_changes_do_not_recursively_deploy(self):
        for path in (
            ".github/workflows/deploy.yml",
            "scripts/deploy_vps_images.sh",
            "scripts/test_deploy_workflow.py",
            "scripts/retain_deploy_backups.py",
            "scripts/test_retain_deploy_backups.py",
        ):
            self.assertIn("- '{}'".format(path), self.workflow)

    def test_database_backup_precedes_container_recreation(self):
        image_verified = self.rollout.index('new_images[$service]=$(docker image inspect')
        transfer_removed = self.rollout.index('rm -- "$stage/images.tar.gz"')
        backup = self.rollout.index("docker exec cqa-db sh -c")
        archive_verified = self.rollout.index('gzip -t "$backup_dir/database.sql.gz.partial"')
        self.assertLess(image_verified, transfer_removed)
        self.assertLess(transfer_removed, backup)
        rollout_started = self.rollout.index("rollout_started=1")
        recreate = self.rollout.index(
            '"${compose[@]}" up -d --no-build', rollout_started
        )
        self.assertLess(backup, archive_verified)
        self.assertLess(archive_verified, rollout_started)
        self.assertLess(rollout_started, recreate)

    def test_disk_budget_keeps_the_reserve_and_tracks_each_phase(self):
        self.assertIn("docker image inspect --format '{{.Size}}'", self.workflow)
        start = self.rollout.index("disk_budget_bytes()")
        end = self.rollout.index("check_memory_capacity()", start)
        budget = self.rollout[start:end]
        simulation = '''
df() {
  printf 'Size Avail\n%s %s\n' "$TEST_DISK_SIZE" "$TEST_FREE_BYTES"
}
'''
        for size, required, free, allowed in [
            (100_000_000_000, 4_000_000_000, 24_000_000_000, True),
            (100_000_000_000, 4_000_000_000, 23_999_999_999, False),
            (20_000_000_000, 4_000_000_000, 9_368_709_119, False),
        ]:
            script = simulation + budget + f"\nrequire_disk_budget /tmp {required}"
            result = subprocess.run(
                ["bash", "-ec", script],
                env={"TEST_DISK_SIZE": str(size), "TEST_FREE_BYTES": str(free)},
                capture_output=True,
            )
            self.assertEqual(result.returncode == 0, allowed, result.stderr)
        pre_load = self.rollout.index("image_bytes + 2 * bundle_bytes + 1073741824")
        load = self.rollout.index("docker image load")
        cap = self.rollout.index("ulimit -f")
        backup = self.rollout.index("mysqldump")
        rollout = self.rollout.index("rollout_started=1")
        self.assertLess(pre_load, load)
        self.assertLess(load, cap)
        self.assertLess(cap, backup)
        self.assertLess(backup, rollout)

    def test_binlogs_are_purged_only_up_to_the_newest_verified_backup(self):
        start = self.workflow.index("for backup in $(ls -d /home/karien/cqa-backups/")
        end = self.workflow.index("set -- $(df -B1 /home/karien ", start)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            for run_id, healthy, intact in [("9", True, True), ("10", True, True), ("12", True, False), ("13", False, True)]:
                backup = root / run_id
                backup.mkdir()
                dump = gzip.compress(b"dump" * 50)
                (backup / "database.sql.gz").write_bytes(dump if intact else dump[:-9])
                (backup / "previous-commit").write_text("commit")
                os.utime(backup / "previous-commit", (int(run_id) * 100,) * 2)
                if healthy:
                    (backup / "health.json").write_text("{}")
            purge = self.workflow[start:end].replace("/home/karien/cqa-backups", directory)
            field = directory.count("/") + 2
            purge = purge.replace("-k5,5nr", f"-k{field},{field}nr")
            # The VPS has GNU stat; the one of macOS takes other options.
            simulation = 'docker() { echo "$@"; }\n'
            if sys.platform == "darwin":
                simulation += '''
stat() {
  test "$1 $2" = "-c %Y" || return 1
  "$TEST_PYTHON" -c 'import os, sys; print(int(os.stat(sys.argv[1]).st_mtime))' "$3"
}
'''
            result = subprocess.run(
                ["bash", "-euc", simulation + purge],
                env={**os.environ, "TEST_PYTHON": sys.executable}, capture_output=True, text=True,
            )
        self.assertEqual(result.returncode, 0, result.stderr)
        # stdout carries the staging path back to the workflow.
        self.assertEqual(result.stdout, "")
        self.assertIn("exec cqa-db ", result.stderr)
        self.assertIn("PURGE BINARY LOGS BEFORE", result.stderr)
        self.assertEqual(result.stderr.split()[-1], "1000")

    def test_ram_capacity_rechecks_transient_shortage_at_the_same_threshold(self):
        start = self.rollout.index("check_memory_capacity()")
        end = self.rollout.index("# Compare effective service configuration", start)
        memory = self.rollout[start:end]
        simulation = r"""
sample=0
awk() {
  sample=$((sample + 1))
  available=7340031
  if [ "$sample" -eq "$TEST_RECOVERY_SAMPLE" ]; then
    available=7340032
  fi
  printf 'MemTotal: 20971520 kB\nMemAvailable: %s kB\n' "$available" |
    command awk "$1"
}
sleep() {
  [ "$1" -eq 10 ]
}
"""
        for recovery_sample, expected_checks, allowed in [(1, 1, True), (3, 3, True), (0, 25, False)]:
            with self.subTest(recovery_sample=recovery_sample):
                result = subprocess.run(
                    ["bash", "-ec", simulation + memory + "\ncheck_memory_capacity"],
                    env={"TEST_RECOVERY_SAMPLE": str(recovery_sample)},
                    capture_output=True,
                )
                self.assertEqual(result.returncode == 0, allowed, result.stderr)
                self.assertEqual(result.stdout.count(b"required 7168 MiB"), expected_checks)
                if not allowed:
                    self.assertIn(b"Capacity blocked", result.stderr)

    def test_browser_run_override_follows_the_checked_out_revision(self):
        self.assertIn('compose+=(-f docker-compose.browser-run.yml)', self.rollout)
        self.assertIn(
            'use_checkout_compose\nrequire_warehouse_url\nbefore_config=$(compose_snapshot)',
            self.rollout,
        )
        self.assertIn(
            'git switch --detach "$revision"\ncheckout_changed=1\nuse_checkout_compose\nafter_config=$(compose_snapshot)',
            self.rollout,
        )
        self.assertIn(
            'git switch --detach "$previous_commit" || recovered=0\n    use_checkout_compose',
            self.rollout,
        )

    def test_missing_or_malformed_warehouse_url_stops_before_anything_changes(self):
        start = self.rollout.index("require_warehouse_url() {")
        end = self.rollout.index("# Keep at most the newest numeric rollback tag", start)
        check = (
            "set -Eeuo pipefail\ncompose=(fake_compose)\n"
            'fake_compose() { echo "warning about hunter2" >&2; printf "%s" "$TEST_CONFIG"; }\n'
            + self.rollout[start:end]
            + "\nrequire_warehouse_url\necho continued"
        )

        def config(environment):
            return json.dumps({"services": {"app": {"environment": environment}}})

        for text, problem in [
            (config({"POSTGRES_URL": "postgresql://reader:hunter2@db.test:5432/sales"}), None),
            (config({"POSTGRES_URL": "postgres://reader:hunter2%40@db.test/sales?sslmode=require"}), None),
            (config({"POSTGRES_URL": "postgresql://reader:hunter2@:'1@[::1]:5432?sslrootcert=/etc/ca.pem"}), None),
            (config({"POSTGRES_URL": "host=db.test password=hunter2 sslmode=disable"}), None),
            (config({"POSTGRES_URL": ""}), "is not set"),
            (config({"POSTGRES_URL": "  "}), "is not set"),
            (config({"POSTGRES_URL": None}), "is not set"),
            (config({"DB_HOST": "db"}), "is not set"),
            (config({"POSTGRES_URL": "postgresql://reader:hunter2%@db.test/sales"}), "is not valid"),
            (config({"POSTGRES_URL": "postgresql://reader:hunter2#1@db.test/sales"}), "is not valid"),
            (config({"POSTGRES_URL": "postgresql://reader:hunter2/1@db.test/sales"}), "is not valid"),
            (config({"POSTGRES_URL": "postgresql://reader:hunter2@db.test/sales "}), "is not valid"),
            (config({"POSTGRES_URL": "reader:hunter2@db.test/sales"}), "is not valid"),
            (config({"POSTGRES_URL": "postgresql:/reader:hunter2@db.test/sales"}), "is not valid"),
            (config(None), "could not read the VPS .env"),
            ("", "could not read the VPS .env"),
        ]:
            with self.subTest(text=text):
                result = subprocess.run(
                    ["bash", "-c", check],
                    env={**os.environ, "TEST_CONFIG": text},
                    capture_output=True,
                    text=True,
                )
                self.assertEqual(result.returncode == 0, problem is None, result.stderr)
                self.assertEqual("continued" in result.stdout, problem is None)
                self.assertNotIn("hunter2", result.stdout + result.stderr)
                self.assertIn(problem or "", result.stderr)
        call = self.rollout.index("\nrequire_warehouse_url\n")
        for later in ("git fetch", "docker image load", 'git switch --detach "$revision"', "rollout_started=1"):
            self.assertLess(call, self.rollout.index(later, call))
        self.assertNotIn("git switch", self.rollout[end:call])

    def test_provisions_a_persistent_secret_without_printing_or_overwriting_it(self):
        start = self.rollout.index("provision_personal_zalo_chatbot_secret() {")
        end = self.rollout.index('exec 9>"$backup_root/.deploy.lock"', start)
        provision = self.rollout[start:end] + "\nprovision_personal_zalo_chatbot_secret"
        with tempfile.TemporaryDirectory() as directory:
            env = Path(directory) / ".env"
            env.write_text('DB_HOST=db\nPERSONAL_ZALO_CHATBOT_SECRET= "" # placeholder')
            result = subprocess.run(
                ["bash", "-ec", provision], cwd=directory, check=True, capture_output=True
            )
            first = env.read_text()
            self.assertRegex(first, r"^DB_HOST=db\nPERSONAL_ZALO_CHATBOT_SECRET=[0-9a-f]{64}\n$")
            self.assertEqual(result.stdout, b"")
            self.assertEqual(result.stderr, b"")
            self.assertEqual(env.stat().st_mode & 0o777, 0o600)
            subprocess.run(["bash", "-ec", provision], cwd=directory, check=True)
            self.assertEqual(env.read_text(), first)

    def test_provisions_a_gateway_admin_secret_without_printing_or_overwriting_it(self):
        start = self.rollout.index("provision_personal_zalo_gateway_admin_secret() {")
        end = self.rollout.index('exec 9>"$backup_root/.deploy.lock"', start)
        provision = self.rollout[start:end] + "\nprovision_personal_zalo_gateway_admin_secret"
        with tempfile.TemporaryDirectory() as directory:
            env = Path(directory) / ".env"
            env.write_text('DB_HOST=db\nPERSONAL_ZALO_GATEWAY_ADMIN_SECRET= "" # placeholder')
            result = subprocess.run(
                ["bash", "-ec", provision], cwd=directory, check=True, capture_output=True
            )
            first = env.read_text()
            self.assertRegex(first, r"^DB_HOST=db\nPERSONAL_ZALO_GATEWAY_ADMIN_SECRET=[0-9a-f]{64}\n$")
            self.assertEqual(result.stdout, b"")
            self.assertEqual(result.stderr, b"")
            self.assertEqual(env.stat().st_mode & 0o777, 0o600)
            subprocess.run(["bash", "-ec", provision], cwd=directory, check=True)
            self.assertEqual(env.read_text(), first)

    def test_rejects_short_or_reused_gateway_admin_secret(self):
        start = self.rollout.index("provision_personal_zalo_gateway_admin_secret() {")
        end = self.rollout.index('exec 9>"$backup_root/.deploy.lock"', start)
        provision = self.rollout[start:end] + "\nprovision_personal_zalo_gateway_admin_secret"
        with tempfile.TemporaryDirectory() as directory:
            env = Path(directory) / ".env"
            env.write_text("PERSONAL_ZALO_GATEWAY_ADMIN_SECRET=short\n")
            short = subprocess.run(["bash", "-ec", provision], cwd=directory, capture_output=True)
            self.assertNotEqual(short.returncode, 0)
            self.assertEqual(env.read_text(), "PERSONAL_ZALO_GATEWAY_ADMIN_SECRET=short\n")

            shared = "a" * 64
            env.write_text(
                f"PERSONAL_ZALO_CHATBOT_SECRET={shared}\n"
                f"PERSONAL_ZALO_GATEWAY_ADMIN_SECRET={shared}\n"
            )
            reused = subprocess.run(["bash", "-ec", provision], cwd=directory, capture_output=True)
            self.assertNotEqual(reused.returncode, 0)

    def test_retention_runs_after_every_success_gate(self):
        app_health = self.rollout.index('test "$healthy" = 1')
        schema = self.rollout.index('test "$table_count" = 12')
        frontend = self.rollout.index("ServiceQuality-*.js", schema)
        nginx = self.rollout.index("docker exec cqa-nginx nginx -t", frontend)
        gateway = self.rollout.index("http://127.0.0.1:3100/health", nginx)
        public = self.rollout.index(
            "mv -- \"$backup_dir/health.pending.json\"", gateway
        )
        retention = self.rollout.index(
            "python3 scripts/retain_deploy_backups.py", public
        )
        self.assertEqual(
            sorted((app_health, schema, frontend, nginx, gateway, public, retention)),
            [app_health, schema, frontend, nginx, gateway, public, retention],
        )

    def test_failure_path_restores_each_selected_service(self):
        subprocess.run(["bash", "-n", str(ROLLOUT)], check=True)
        self.assertIn("services=(app nginx personal-zalo-gateway)", self.rollout)
        self.assertIn(
            "services=(app nginx personal-zalo-gateway)",
            self.rollout,
        )
        self.assertIn('for service in "${selected[@]}"; do', self.rollout)
        self.assertIn(
            'docker image tag "${rollback_tags[$service]}" "${old_tags[$service]}"',
            self.rollout,
        )
        self.assertIn(
            '"${compose[@]}" up -d --no-build --pull never --no-deps "${selected[@]}"',
            self.rollout,
        )

    def test_rollback_image_retention_runs_after_every_success_gate(self):
        backup_retention = self.rollout.index("python3 scripts/retain_deploy_backups.py")
        rollback_retention = self.rollout.index("if ! retain_rollback_images; then")
        self.assertLess(backup_retention, rollback_retention)

    def test_retain_rollback_images_keeps_newest_and_preserves_active_and_non_numeric(self):
        start = self.rollout.index("retain_rollback_images() {")
        end = self.rollout.index("provision_personal_zalo_chatbot_secret() {", start)
        helper = self.rollout[start:end]
        with tempfile.TemporaryDirectory() as directory:
            removed_log = Path(directory) / "removed.log"
            script = f'''
services=(app nginx personal-zalo-gateway)
docker() {{
  if [[ "$1 $2" == "ps -a" ]]; then
    printf '%s\n' "cqa-personal-zalo-app" "cqa-nginx:rollback-4" "langflowai/langflow:latest"
    return 0
  fi
  if [[ "$1 $2" == "image ls" ]]; then
    case "$5" in
      cqa-app)
        printf '%s\n' "ci-abc" "rollback-9" "rollback-manual" "rollback-100" "rollback-10" "<none>"
        ;;
      cqa-nginx)
        printf '%s\n' "rollback-4" "rollback-5"
        ;;
      cqa-personal-zalo-gateway)
        printf '%s\n' "rollback-77"
        ;;
    esac
    return 0
  fi
  if [[ "$1 $2" == "image rm" ]]; then
    printf '%s\n' "$3" >> {str(removed_log)!r}
    return 0
  fi
  echo "unexpected docker call: $*" >&2
  return 1
}}
{helper}
retain_rollback_images
'''
            result = subprocess.run(
                ["bash", "-ec", script],
                check=True,
                capture_output=True,
                text=True,
            )
            self.assertEqual(
                removed_log.read_text().splitlines(),
                ["cqa-app:rollback-10", "cqa-app:rollback-9"],
            )
            self.assertIn("Removed old rollback image cqa-app:rollback-10", result.stdout)
            self.assertIn("Removed old rollback image cqa-app:rollback-9", result.stdout)


if __name__ == "__main__":
    unittest.main()
