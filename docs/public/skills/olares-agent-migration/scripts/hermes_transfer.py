"""User-initiated, offline transfer between fixed Olares application pairs."""
import argparse
import json
import re
import shutil
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path

PAIRS = {
    "hermes": ("hermesagent", "hermesagent2", "home", "hermes"),
}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def cli(*args):
    exe = shutil.which("olares-cli.cmd" if sys.platform == "win32" else "olares-cli")
    if not exe:
        exe = shutil.which("olares-cli")
    require(exe, "Install olares-cli and sign in first.")
    result = subprocess.run([exe, *args], stdin=subprocess.DEVNULL,
                            capture_output=True, timeout=620)
    require(result.returncode == 0, " ".join(args[:2]) + " failed. Check login, space and app status.")
    return result.stdout.decode("utf-8").strip()


def state(app):
    row = json.loads(cli("market", "status", app, "-a", "-o", "json"))
    require(row["name"] == app and row["version"].startswith("1."), "Unexpected app or version")
    return row["state"]


def resume_with_guard(app, cli, sleep):
    import json
    def blocked():
        row = json.loads(cli('market','status',app,'-a','-o','json'))
        return (row.get('name') == app and row.get('state') == 'resumeFailed'
                and 'another operation (install/upgrade/rollback) is in progress' in (row.get('message') or ''))
    for attempt in range(2):
        try:
            cli('market','resume',app,'--watch','--watch-interval','5s','--watch-timeout','6m')
            return
        except RuntimeError:
            if attempt or not blocked():
                raise
            sleep(25)
            if not blocked():
                raise

def switch(app, want):
    current = state(app)
    if current == want:
        return
    require((current, want) in {("running", "stopped"), ("stopped", "running"),
                               ("resumeFailed", "running")}, "Check app state: " + current)
    print(app, current, "->", want, flush=True)
    if want == 'running':
        resume_with_guard(app, cli, time.sleep)
    else:
        cli("market", "stop", app,
        "--watch", "--watch-interval", "5s", "--watch-timeout", "6m")
    require(state(app) == want, "Check app state")
    if want == "stopped":
        time.sleep(15)


def entries(path):
    items = json.loads(cli("files", "ls", path, "-o", "json"))["items"]
    require(not any(i["isSymlink"] for i in items), "Unexpected link in control directory")
    return {i["name"]: i for i in items}


def read(path):
    return cli("files", "cat", path)


def put(folder, name, value):
    require(name not in entries(folder), "Concurrent request")
    with tempfile.TemporaryDirectory() as tmp:
        path = Path(tmp) / name
        path.write_text(value, encoding="ascii")
        cli("files", "upload", str(path), folder)
    require(read(folder + name) == value, "Check pending request")


def finish(box, receipt, pending):
    if pending:
        require(re.fullmatch("[a-f0-9]{32}", pending) and receipt["request"] == pending,
                "Different pending request")
        # Remove only the completed job's temporary material. Never delete a profile.
        snapshot = "snapshot-" + pending + ".zip"
        if snapshot in entries(box):
            cli("files", "delete", box + snapshot, "--force")
        policy = 'acl-'+pending+'.json'
        if policy in entries(box):
            cli("files","delete",box+policy,"--force")
        require(read(box + "import.request") == pending, "Changed request")
        cli("files", "delete", box + "import.request", "--force")


def grants(old):
    # User integration keys are rebound by the destination chart, never exported.
    env = json.loads(cli('settings','apps','env','get',old,'-o','json'))
    result = {}
    for row in env:
        key = row['envName']
        if key not in ('TELEGRAM_ALLOWED_USERS','DISCORD_ALLOWED_USERS','GATEWAY_ALLOWED_USERS','GATEWAY_ALLOW_ALL_USERS'):
            continue
        value = str(row.get('value') or row.get('default') or '').strip()
        if key == 'GATEWAY_ALLOW_ALL_USERS':
            if value.lower() not in ('','0','false','off','no'):
                result[key] = 'true'
        elif value:
            ids = [i.strip() for i in value.split(',')]
            result[key] = ','.join(ids) if all(re.fullmatch('[1-9][0-9]{0,19}', i) for i in ids) else '*'
    return json.dumps(result,sort_keys=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", choices=PAIRS)
    parser.add_argument("action", choices=["status", "migrate", "rollback"])
    parser.add_argument("--confirm", action="store_true", help="Allow downtime and profile switch")
    parser.add_argument("--stage-only", action="store_true", help="Leave both apps stopped after staging")
    args = parser.parse_args()
    old, new, folder, kind = PAIRS[args.app]
    root = "drive/Data/" + new + "/"
    box = root + "migration/"
    profiles = root + "agent/"
    request = box + "import.request"
    require(read(box + "import-v1") == kind, "Install the migration-enabled target first")
    files = entries(box)
    dirs = entries(profiles)
    result = json.loads(read(box + "result.json"))
    status = result["status"]
    receipt = json.loads(read(box + "import-receipt.json")) if "import-receipt.json" in files else {}
    pending = read(request) if "import.request" in files else None
    print(old, "->", new, status, "pending:", bool(pending), flush=True)
    if args.action == "status":
        print(new, state(new))
        return
    require(args.confirm, "Back up both apps. Pass --confirm to stop and switch profiles.")
    require(not any(k.startswith("restore-") or k == "backup" for k in files), "Backup/restore in progress")
    code = receipt.get("id", "")
    valid = re.fullmatch("[a-f0-9]{64}", code) and code == result.get("id")
    if status == "ROLLED_BACK" or "rolled-back" in dirs:
        require(args.action == "rollback" and status == "ROLLED_BACK" and "live" in dirs
                and "rolled-back" in dirs, "Rollback archive protected. Do not overwrite it.")
        switch(new, "running")
        print("ROLLED_BACK (unchanged)")
        return
    if status == "IMPORTED":
        require(valid and "previous" in dirs and "live" in dirs, "Unverified import")
        finish(box, receipt, pending)
        if args.action == "migrate":
            require(not any(k.startswith("rollback-") for k in files), "Rollback pending")
            switch(new, "running")
            print("IMPORTED (unchanged)")
            return
    if args.action == "rollback":
        require(valid and status == "IMPORTED", "No verified import")
    require(state(old) in ("running", "stopped"), "Check old app")
    switch(old, "stopped")
    switch(new, "stopped")
    if args.action == "rollback":
        require(valid and status == "IMPORTED", "No verified import")
        name = "rollback-" + code
        if name not in files:
            put(box, name, "rollback " + code)
        require(read(box + name) == "rollback " + code, "Invalid rollback request")
        want = "ROLLED_BACK"
    else:
        require(not any(k.startswith("rollback-") for k in files), "Rollback pending")
        if not pending:
            require("live" in dirs and "previous" not in dirs, "Existing rollback copy protected")
            pending = uuid.uuid4().hex
            snapshot = box + "snapshot-" + pending + ".zip"
            cli("files", "compress", "drive/Data/" + old + "/" + folder + "/",
                snapshot, "--preserve-symlinks", "--wait")
            require(state(old) == state(new) == "stopped", "Apps restarted during snapshot")
            put(box, "acl-"+pending+".json", grants(old))
            put(box, "import.request", pending)
        require(re.fullmatch("[a-f0-9]{32}", pending), "Invalid request")
        if args.stage_only:
            print("STAGED. Run migrate --confirm to resume.")
            return
        want = "IMPORTED"
    switch(new, "running")
    result = json.loads(read(box + "result.json"))
    receipt = json.loads(read(box + "import-receipt.json"))
    require(result.get("status") == want and result.get("id") == receipt["id"]
            and (receipt["request"] == pending if want == "IMPORTED" else code == receipt["id"]),
            "Check migration/result.json before retrying")
    if want == "IMPORTED":
        finish(box, receipt, pending)
    print(want, result.get("history", {}))


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as exc:
        print(str(exc) if isinstance(exc, RuntimeError) else type(exc).__name__, file=sys.stderr)
        sys.exit(1)
