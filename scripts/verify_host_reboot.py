"""Check a packaged Ubuntu host before and after an operator-initiated reboot."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import time

ROOT = Path("/opt/bitriver-live")
ENV = Path("/etc/bitriver-live/bitriver.env")
COMPOSE = ROOT / "deploy/docker-compose.yml"
UNIT = "bitriver-live-compose.service"
HEALTHY = {"bitriver-live", "ome", "postgres", "redis", "srs", "srs-controller", "transcoder"}
RUNNING = HEALTHY | {"viewer", "transcoder-public"}
INIT = {"ome-config", "ome-health-token-check", "postgres-migrations", "srs-config"}


class CheckFailed(Exception):
    """Only fixed messages and known service names may be reported."""


def run(check, *args):
    try:
        return subprocess.run(
            args, cwd=ROOT, check=True, timeout=180, capture_output=True,
            stdin=subprocess.DEVNULL, text=True,
        ).stdout.strip()
    except (subprocess.SubprocessError, OSError, UnicodeError):
        raise CheckFailed(check) from None


def inventory(output):
    # Compose emits newline-delimited objects or a single JSON array.
    rows = json.loads(output) if output.startswith("[") else [
        json.loads(line) for line in output.splitlines()
    ]
    images = {}
    for row in rows:
        name = row["Service"]
        if name not in RUNNING | INIT:
            continue
        if name in images:
            raise CheckFailed(f"duplicate service {name}")
        if name in INIT:
            if row["State"] != "exited" or row["ExitCode"] != 0:
                raise CheckFailed(f"initialization failed for {name}")
        elif row["State"] != "running" or (
            row.get("Health") != "healthy" and (name in HEALTHY or row.get("Health"))
        ):
            raise CheckFailed(f"service not ready, check {name}")
        if not re.search(r"@sha256:[a-f0-9]{64}$", row["Image"]):
            raise CheckFailed(f"missing image digest for {name}")
        images[name] = row["Image"]
    missing = (RUNNING | INIT) - images.keys()
    if missing:
        raise CheckFailed("missing services " + ", ".join(sorted(missing)))
    return hashlib.sha256(json.dumps(images, sort_keys=True).encode()).hexdigest()


def digest(path):
    checksum = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            checksum.update(block)
    return checksum.hexdigest()


def check_host():
    for query, expected in (("is-enabled", "enabled"), ("is-active", "active")):
        message = f"expected {UNIT} to be {expected}"
        if run(message, "systemctl", query, UNIT) != expected:
            raise CheckFailed(message)
    if ENV.is_symlink() or stat.S_IMODE(ENV.stat().st_mode) != 0o600 or not (ROOT / ".env").samefile(ENV):
        raise CheckFailed("check installed environment link and mode 0600")
    compose = ("docker", "--context", "default", "compose", "--file", COMPOSE, "--env-file", ENV)
    images = inventory(run("Compose status failed", *compose, "ps", "--all", "--format", "json"))
    run("nginx cannot traverse the media mount, check transcoder directory permissions",
        *compose, "exec", "-T", "--user", "nginx", "transcoder-public",
        "sh", "-ec", "test -x /work && test -x /work/public")
    cli = ROOT / "bin/bitriver"
    run("environment validation failed", cli, "env", "validate", "--env-file", ENV)
    run("smoke failed", cli, "smoke", "--env-file", ENV, "--compose-file", COMPOSE)
    return {
        "machine": digest(Path("/etc/machine-id")),
        "boot": digest(Path("/proc/sys/kernel/random/boot_id")),
        "environment": digest(ENV),
        "compose": digest(COMPOSE),
        "cli": digest(cli),
        "launcher": digest(ROOT / "bin/bitriver-live"),
        "images": images,
        "time": int(time.time()),
    }


def compare(before, after):
    if not isinstance(before, dict) or before.keys() != after.keys() or type(before["time"]) is not int:
        raise CheckFailed("invalid baseline")
    if not 0 <= after["time"] - before["time"] <= 86400:
        raise CheckFailed("baseline is outside the 24 hour reboot window")
    if before["machine"] != after["machine"]:
        raise CheckFailed("different machine")
    if not re.fullmatch(r"[0-9a-f]{64}", before["boot"]) or before["boot"] == after["boot"]:
        raise CheckFailed("no new kernel boot detected")
    for key in ("environment", "compose", "cli", "launcher", "images"):
        if before[key] != after[key]:
            raise CheckFailed(f"{key} changed across reboot")


def load_baseline(path):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as source:
        info = os.fstat(source.fileno())
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid()
                or stat.S_IMODE(info.st_mode) != 0o600 or info.st_size > 4096):
            raise CheckFailed("expected an operator-owned private baseline with mode 0600")
        return json.load(source)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("before", "after"))
    parser.add_argument("--state", required=True, type=Path, help="private baseline in a persistent directory")
    args = parser.parse_args()
    if not sys.platform.startswith("linux"):
        parser.error("run on the installed Linux host")
    try:
        before = load_baseline(args.state) if args.phase == "after" else None
        current = check_host()
        if args.phase == "before":
            with os.fdopen(os.open(args.state, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as output:
                json.dump(current, output)
        else:
            compare(before, current)
    except FileExistsError:
        sys.exit("FAIL choose a new baseline path")
    except CheckFailed as error:
        sys.exit(f"FAIL {error}")
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        sys.exit("FAIL check installed files, private baseline and Compose JSON")
    print(json.dumps({"phase": args.phase, "checked_at_unix": current["time"],
                      "result": "pass", "running": len(RUNNING), "completed": len(INIT),
                      "smoke": "pass", "nginx_traversal": "pass"}))


if __name__ == "__main__":
    main()
