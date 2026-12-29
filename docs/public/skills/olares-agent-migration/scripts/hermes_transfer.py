"""User-initiated, offline transfer between fixed Olares application pairs."""

import argparse
import hashlib
import os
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
    result = subprocess.run([exe, *args], stdin=subprocess.DEVNULL, capture_output=True, timeout=620)
    if result.returncode:
        advice = {
            "compress": "Check free space, source Files permissions and the history folder. Do not delete old data.",
            "resume": "Check the destination in Market. Wait for other operations or free resources before retrying.",
            "stop": "Check both apps in Market. Wait for pending operations to finish.",
            "delete": "Temporary file cleanup is incomplete. Verify the receipt and retry the same command.",
            "upload": "Check free space, Files write permission and pending requests.",
            "ls": "Check the selected installation, directory and Files permissions.",
            "cat": "Open the new app once. Check its migration directory and Files permissions.",
        }.get(args[1], "Check the active Olares account, network and installed Market source.")
        raise RuntimeError(" ".join(args[:2]) + " failed. " + advice)
    return result.stdout.decode("utf-8").strip()


def valid_installation(app, row):
    old, new, *_ = next(iter(PAIRS.values()))
    version = row.get("version")
    return (
        row.get("name") == app
        and isinstance(version, str)
        and bool(version.strip())
        and (app == old or (app == new and re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version) is not None))
    )


def active_status(app, cli):
    # After a source switch, -a may also return an uninstalled record.
    data = json.loads(cli("market", "status", app, "-a", "-o", "json"))
    rows = data if isinstance(data, list) else [data]
    active = [r for r in rows if r.get("name") == app and r.get("state") != "uninstalled"]
    require(len(active) == 1, "Check Market for one active installation of " + app)
    return active[0]


def state(app):
    row = active_status(app, cli)
    require(valid_installation(app, row), "Unexpected app or version")
    return row["state"]


def resume_with_guard(app, cli, sleep):
    import json

    def blocked():
        row = active_status(app, cli)
        return (
            row.get("name") == app
            and row.get("state") == "resumeFailed"
            and "another operation (install/upgrade/rollback) is in progress"
            in (row.get("message") or "")
        )

    for attempt in range(2):
        try:
            cli("market", "resume", app, "--watch", "--watch-interval", "5s", "--watch-timeout", "6m")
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
    require(
        (current, want) in {("running", "stopped"), ("stopped", "running"), ("resumeFailed", "running")},
        "Check app state: " + current,
    )
    print(app, current, "->", want, flush=True)
    if want == "running":
        resume_with_guard(app, cli, time.sleep)
    else:
        cli("market", "stop", app, "--watch", "--watch-interval", "5s", "--watch-timeout", "6m")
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
        require(
            re.fullmatch("[a-f0-9]{32}", pending) and receipt["request"] == pending,
            "Different pending request",
        )
        # Remove only the completed job's temporary material. Never delete a profile.
        snapshot = "snapshot-" + pending + ".zip"
        if snapshot in entries(box):
            cli("files", "delete", box + snapshot, "--force")
        policy = "acl-" + pending + ".json"
        if policy in entries(box):
            cli("files", "delete", box + policy, "--force")
        require(read(box + "import.request") == pending, "Changed request")
        cli("files", "delete", box + "import.request", "--force")


def grants(old):
    # User integration keys are rebound by the destination chart, never exported.
    env = json.loads(cli("settings", "apps", "env", "get", old, "-o", "json"))
    result = {}
    for row in env:
        key = row["envName"]
        if key not in (
            "TELEGRAM_ALLOWED_USERS",
            "DISCORD_ALLOWED_USERS",
            "GATEWAY_ALLOWED_USERS",
            "GATEWAY_ALLOW_ALL_USERS",
        ):
            continue
        value = str(row.get("value") or row.get("default") or "").strip()
        if key == "GATEWAY_ALLOW_ALL_USERS":
            if value.lower() not in ("", "0", "false", "off", "no"):
                result[key] = "true"
        elif value:
            ids = [i.strip() for i in value.split(",")]
            result[key] = ",".join(ids) if all(re.fullmatch("[1-9][0-9]{0,19}", i) for i in ids) else "*"
    return json.dumps(result, sort_keys=True)


# Check names against the exact app ID. The old title is now the new app's title.
LEGACY_TITLES = ("Hermes Agent (Legacy)", "Hermes Agent（旧版）")
PREVIOUS_TITLES = ("Hermes Agent", "Hermes Agent 2")
MARKET_TITLES = ((*LEGACY_TITLES, PREVIOUS_TITLES[0]), PREVIOUS_TITLES)
HISTORY = "state.db"


def verify_pair(old, new):
    installed = json.loads(cli("market", "list", "--mine", "-a", "-o", "json"))
    selected = []
    for app, titles in zip((old, new), MARKET_TITLES):
        title = titles[0]
        matches = [r for r in installed if r.get("name") == app]
        require(
            len(matches) == 1,
            f"Install and open the original {title} ({app}) first. Check the current Olares account. Clones are unsupported.",
        )
        row = matches[0]
        require(
            row.get("title") in titles
            and row.get("source") in ("market.olares", "market.test", "upload")
            and valid_installation(app, row),
            f"Check {title} ({app}) in Market. Select the original source and its supported standalone destination. Do not downgrade.",
        )
        selected.append([app, row["title"], row["version"], row["source"], row["state"]])
    info = cli("market", "get", new, "-s", selected[1][3], "-o", "json")
    actual = hashlib.sha256(Path(__file__).read_bytes()).hexdigest()
    require(
        set(re.findall(r"MIGRATION_SHA256=([a-f0-9]{64})", info)) == {actual},
        "Script verification failed. Check the destination's installed version and Market source. Obtain its matching guide and script. Never bypass the hash check.",
    )
    print("MARKET VERIFIED: titles, IDs, versions, sources and SHA-256", file=sys.stderr)
    return [actual, selected]


PLAN_TTL = 600


def agent_account():
    # Public CLI profile metadata only. Lares owns the confirmation conversation.
    rows = json.loads(cli("profile", "list", "-o", "json"))
    active = [r for r in rows if r.get("current") is True]
    require(
        len(active) == 1 and active[0].get("source") == "platform(lares)" and active[0].get("olaresId"),
        "A platform Lares profile is required. For remote use, run migrate or rollback interactively.",
    )
    return active[0]["olaresId"]


def fingerprint(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def plan_db():
    # Keep one short-lived plan per account and app, outside either app's data.
    import sqlite3

    # Lares can restrict writes to HOME. Loss of temporary storage invalidates the plan.
    root = Path(tempfile.gettempdir()) / f"olares-agent-migration-{os.getuid()}"
    root.mkdir(mode=0o700, exist_ok=True)
    info = root.lstat()
    require(info.st_uid == os.getuid() and not info.st_mode & 0o077, "Unsafe plan directory.")
    db = root / "plans.sqlite"
    require(not root.is_symlink() and not db.is_symlink(), "Invalid plan storage.")
    conn = sqlite3.connect(db)
    conn.execute("CREATE TABLE IF NOT EXISTS plans (scope TEXT PRIMARY KEY, id TEXT, "
                 "action TEXT, digest TEXT, created INTEGER)")
    return conn


def plan(command, scope, token=None, action=None, digest=None):
    from contextlib import closing
    import sqlite3

    try:
        with closing(plan_db()) as db, db:
            db.execute("BEGIN IMMEDIATE")
            now = int(time.time())
            if command == "preview":
                token = uuid.uuid4().hex
                db.execute("DELETE FROM plans WHERE created <= ?", (now - PLAN_TTL,))
                db.execute("INSERT OR REPLACE INTO plans VALUES (?, ?, ?, ?, ?)",
                           (scope, token, action, digest, now))
                return token
            row = db.execute("SELECT action, digest, created FROM plans WHERE scope=? AND id=?",
                             (scope, token)).fetchone()
            require(row, "Unknown, replaced, cancelled or used plan. Preview again.")
            if command != "cancel":
                require(0 <= now - row[2] < PLAN_TTL, "Plan expired. Preview again.")
            if command == "inspect":
                return row[0]
            if command == "execute":
                require((action, digest) == row[:2], "Plan changed. Preview again.")
            # Consume before any operation, so two executions cannot both start.
            db.execute("DELETE FROM plans WHERE scope=? AND id=?", (scope, token))
    except sqlite3.Error:
        raise RuntimeError("Local plan store unavailable. Check storage or use the interactive CLI.") from None


def preview(scope, action, identity, digest, status):
    token = plan("preview", scope, action=action, digest=digest)
    old, new = identity[1]
    print(json.dumps({
        "status": "AWAITING_USER_CONFIRMATION", "action": action,
        "plan_id": token, "expires_in": PLAN_TTL, "profile_status": status,
        "confirmation": {
            "tool": "ask_user_question", "multi_select": False,
            "options": ["Cancel", "Confirm rollback" if action == "rollback" else "Confirm migration"],
            "instruction": "Show one native card now in the user's language with both IDs and the effect. "
                           "Only the explicit confirm option on this card permits execution. "
                           "On cancellation, missing card, timeout or any other response, do not execute.",
        },
        "source": dict(zip(("id", "title", "version", "market", "state"), old)),
        "target": dict(zip(("id", "title", "version", "market", "state"), new)),
        "notice": "Back up both apps first. Both may stop. Only the destination starts on success. "
                  "The original retains its data. No independent backup is created.",
        "effect": ("Restore the previous target profile and archive later edits." if action == "rollback"
                   else "Verify prior import and finish cleanup without replacing later edits."
                   if status == "IMPORTED" else "Replace target without merging histories. Credentials, "
                   "channels and jobs may transfer and become active."),
    }, ensure_ascii=False))


def interactive_required():
    require(
        sys.stdin and sys.stdout and sys.stdin.isatty() and sys.stdout.isatty(),
        "Interactive terminal required. No changes made.",
    )


def consent(action, identity):
    interactive_required()
    old, new = identity[1]
    print("Source:", old[1], old[0], old[2], old[4])
    print("Target:", new[1], new[0], new[2], new[4])
    print(
        "No independent backup is created. Back up both apps yourself. Both stop. The old app stays stopped."
    )
    print(
        "Replace target, keep rollback copy. Credentials may transfer."
        if action == "migrate"
        else "Restore pre-import target and archive all post-import changes."
    )
    expected = action.upper() + " " + new[0]
    start = time.monotonic()
    try:
        reply = input("Type " + expected + " to proceed, Enter to cancel > ")
    except (EOFError, KeyboardInterrupt):
        raise RuntimeError("Cancelled. No changes made.")
    require(
        reply.strip() == expected and time.monotonic() - start < 600,
        "Cancelled or expired. No changes made.",
    )


REJECTED = (
    "Import rejected. Do not retry automatically or remove either app. Keep both profiles, the request and snapshot. "
    "Check migration/result.json and available space. Contact support with the status and phase only. Never share the ZIP or credentials."
)
STOPPED = (
    "The original app stays stopped to prevent duplicate replies and scheduled jobs. Its data is retained. "
    "Check chats, models, channels and schedules in the new app. To switch back, stop the new app first, then start the original. "
    "New changes do not sync back. No independent backup was created."
)
PHASE = "preflight"


def progress(phase):
    global PHASE
    PHASE = phase
    print("Step:", phase, flush=True)


def advise(old, new):
    print(f"Stopped during {PHASE}.", file=sys.stderr)
    if PHASE == "preflight":
        print(
            "This run did not stop or modify either app. Resolve the issue above and request a new preview.",
            file=sys.stderr,
        )
    else:
        print(
            f"Either app may be stopped. Check {old} and {new} in Market and run status before retrying. "
            "Keep both apps and all migration files. Never run them or two transfers together. "
            "Wait for any in-progress operation to finish. If status is REJECTED or the receipt is inconsistent, stop and contact support. "
            "Otherwise retry the same action only after the first process exits. If switching back, stop the new app first.",
            file=sys.stderr,
        )


def report(status, pending):
    print("Status:", status, "pending:", bool(pending))
    if status == "REJECTED":
        print(REJECTED)
    elif status == "ROLLED_BACK":
        print(
            "Previous profile restored. Imported changes are archived. Do not import over the archive."
        )
    elif status == "IMPORTED":
        print(
            "Check the new app and receipt. Keep the original stopped to avoid duplicate replies and scheduled jobs."
        )
    elif pending:
        print(
            "An import is pending. Keep the snapshot. If the prior process exited, retry the same import."
        )
    elif status == "FRESH":
        print("No completed transfer. Check both apps and back up before starting.")


def snapshot_state(box, profiles):
    files = entries(box)
    dirs = entries(profiles)
    result = json.loads(read(box + "result.json"))
    receipt = json.loads(read(box + "import-receipt.json")) if "import-receipt.json" in files else {}
    pending = read(box + "import.request") if "import.request" in files else None
    return set(files), set(dirs), result, receipt, pending


def history_check(old, folder):
    directory, filename = HISTORY.rsplit("/", 1) if "/" in HISTORY else ("", HISTORY)
    path = f"drive/Data/{old}/{folder}/" + (directory + "/" if directory else "")
    rows = json.loads(cli("files", "ls", path, "-o", "json"))["items"]
    require(
        any(i["name"] == filename and not i["isSymlink"] and int(i["size"]) > 0 for i in rows),
        f"No chat database found at {path}{filename}. If you have no history, start fresh. Otherwise check the source and Files access. Never create an empty database.",
    )
    db = next(i for i in rows if i["name"] == filename)
    return [db["size"], db.get("modified")]


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("app", choices=PAIRS)
    commands = parser.add_subparsers(dest="command", required=True)
    for name in ("status", "migrate", "rollback"):
        commands.add_parser(name)
    commands.add_parser("preview", allow_abbrev=False).add_argument(
        "--action", choices=("migrate", "rollback"), default="migrate")
    for name in ("execute", "cancel"):
        commands.add_parser(name, allow_abbrev=False).add_argument("--plan-id", required=True)
    args = parser.parse_args()
    old, new, folder, kind = PAIRS[args.app]
    action = args.command
    if args.command in ("migrate", "rollback"):
        interactive_required()
    elif args.command in ("preview", "execute", "cancel"):
        account = agent_account()
        scope = fingerprint([account, old, new])
        if args.command == "preview":
            action = args.action
        else:
            require(re.fullmatch("[a-f0-9]{32}", args.plan_id), "Invalid plan ID.")
            if args.command == "cancel":
                plan("cancel", scope, args.plan_id)
                print("CANCELLED. No app changes.")
                return
            action = plan("inspect", scope, args.plan_id)
            require(action in ("migrate", "rollback"), "Invalid plan action.")
    root = f"drive/Data/{new}/"
    box = root + "migration/"
    profiles = root + "agent/"
    request = box + "import.request"
    if args.command == "status":
        print("Source", old, state(old), "Target", new, state(new))
        files, dirs, result, receipt, pending = snapshot_state(box, profiles)
        report(result["status"], pending)
        return
    identity = verify_pair(old, new)
    require(
        read(box + "import-v1") == kind,
        "Open the destination once. Check its installed version and wait for initialization.",
    )
    before = snapshot_state(box, profiles)
    files, dirs, result, receipt, pending = before
    status = result["status"]
    if args.command != "preview":
        report(status, pending)
    history = None
    require(status != "REJECTED", REJECTED)
    require(
        status in ("FRESH", "IMPORTED", "ROLLED_BACK"),
        "Unexpected migration status. Keep all files and contact support.",
    )
    require(
        not any(k.startswith("restore-") or k == "backup" for k in files),
        "Backup or restore in progress. Wait for it to finish before retrying.",
    )
    code = receipt.get("id", "")
    valid = re.fullmatch("[a-f0-9]{64}", code) and code == result.get("id")
    if status == "ROLLED_BACK" or "rolled-back" in dirs:
        require(
            action == "rollback"
            and status == "ROLLED_BACK"
            and "live" in dirs
            and "rolled-back" in dirs,
            "Rollback archive protected. The imported profile is in agent/rolled-back. Keep it and the live profile. Contact support before another import.",
        )
        print("ROLLED_BACK (unchanged)")
        return
    if status == "IMPORTED":
        require(
            valid and "previous" in dirs and "live" in dirs,
            "Unverified import. Preserve both profiles and contact support.",
        )
    if action == "rollback":
        require(
            status == "IMPORTED" and valid,
            "No verified import to undo. Check status and the selected app. Do not restore or delete files manually.",
        )
    else:
        require(
            not any(k.startswith("rollback-") for k in files),
            "Rollback pending. Check status and finish rollback first.",
        )
        if status == "FRESH" and pending is None:
            require(
                "live" in dirs and "previous" not in dirs,
                "Existing rollback copy protected. Check migration/result.json with support.",
            )
            history = history_check(old, folder)
    if pending is not None:
        require(
            re.fullmatch("[a-f0-9]{32}", pending), "Invalid request. Keep the files and contact support."
        )
        if status == "FRESH":
            require(
                "acl-" + pending + ".json" in files,
                "Missing pending channel policy. Preserve both profiles and contact support.",
            )
            require(
                "snapshot-" + pending + ".zip" in files,
                "Missing pending snapshot. Do not create a replacement. Contact support.",
            )
    require(
        identity[1][0][-1] in ("running", "stopped")
        and identity[1][1][-1] in ("running", "stopped", "resumeFailed"),
        "Apps are busy. Wait for a stable Market state.",
    )
    if args.command in ("preview", "execute"):
        digest = fingerprint([identity, action, sorted(files), sorted(dirs), result, receipt, pending, history])
        require(agent_account() == account, "Account changed. Preview again.")
        if args.command == "preview":
            preview(scope, action, identity, digest, status)
            return
        plan("execute", scope, args.plan_id, action, digest)
        print("EXECUTING", action, old, "->", new, flush=True)
    else:
        consent(action, identity)
        require(
            identity == verify_pair(old, new) and before == snapshot_state(box, profiles),
            "Apps or transfer files changed. Check status and request a new preview.",
        )
    if status == "IMPORTED":
        progress("verify previous import")
        finish(box, receipt, pending)
        if action == "migrate":
            require(
                state(old) == "stopped",
                "Both versions may be active. Check schedules and stop the original before resuming the new app.",
            )
            switch(new, "running")
            print("IMPORTED (unchanged)", STOPPED)
            return
    progress("stop apps")
    switch(old, "stopped")
    if not (identity[1][1][-1] == "resumeFailed" and pending):
        switch(new, "stopped")
    if action == "rollback":
        progress("submit rollback")
        name = "rollback-" + code
        if name not in files:
            put(box, name, "rollback " + code)
        require(
            read(box + name) == "rollback " + code,
            "Invalid rollback request. Preserve files and contact support.",
        )
        want = "ROLLED_BACK"
    else:
        if not pending:
            progress("create snapshot")
            pending = uuid.uuid4().hex
            snapshot = box + "snapshot-" + pending + ".zip"
            cli(
                "files",
                "compress",
                "drive/Data/" + old + "/" + folder + "/",
                snapshot,
                "--preserve-symlinks",
                "--wait",
            )
            require(
                state(old) == state(new) == "stopped",
                "App restarted during snapshot. Check status before retrying.",
            )
            progress("transfer channel access settings")
            policy = grants(old)
            require(
                len(policy.encode()) < 65536,
                "Channel settings are too large. Keep both profiles and contact support.",
            )
            put(box, "acl-" + pending + ".json", policy)
            progress("submit import")
            put(box, "import.request", pending)
        want = "IMPORTED"
    progress("start destination")
    switch(new, "running")
    progress("verify result")
    result = json.loads(read(box + "result.json"))
    require(result.get("status") != "REJECTED", REJECTED)
    require(
        result.get("status") == want,
        "Result not confirmed. Check migration/result.json before retrying.",
    )
    receipt = json.loads(read(box + "import-receipt.json"))
    require(
        result.get("id") == receipt["id"]
        and (receipt["request"] == pending if want == "IMPORTED" else code == receipt["id"]),
        "Receipt mismatch. Preserve both profiles and contact support.",
    )
    if want == "IMPORTED":
        progress("clean temporary snapshot")
        finish(box, receipt, pending)
    print(want, result.get("history", {}))
    if want == "ROLLED_BACK":
        print("Pre-import target restored. Changes since import are archived in agent/rolled-back.")
    print(STOPPED)


if __name__ == "__main__":
    try:
        main()
    except (
        RuntimeError,
        OSError,
        ValueError,
        KeyError,
        TypeError,
        AttributeError,
        subprocess.TimeoutExpired,
        KeyboardInterrupt,
    ) as exc:
        print(
            (
                str(exc)
                if isinstance(exc, RuntimeError)
                else "Interrupted or unreadable response. Check connectivity, login and Files access."
            ),
            file=sys.stderr,
        )
        advise(*next(iter(PAIRS.values()))[:2])
        sys.exit(1)
