"""User-initiated, offline transfer between fixed Olares application pairs."""

import argparse
import hashlib
import os
import unicodedata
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
        and (app == old or (app == new and re.fullmatch(r"1\.\d+\.\d+", version) is not None))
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


def events():
    sid = os.getenv("DSH_SESSION_ID", "")
    require(
        re.fullmatch(r"session-[0-9a-f-]{36}", sid),
        "Cannot verify this Lares session. Start a new chat or use the signed-in remote CLI in a terminal.",
    )
    root = Path("/data/lares/dsh-home/sessions")
    # Only the current DSH session in a known workspace can authorize this action.
    matches = []
    for workspace in ("--data-workspace--", "--app--"):
        directory = root / workspace / sid
        require(directory.resolve() == directory, "Invalid Lares session path.")
        if directory.is_dir():
            matches.append(directory)
    require(len(matches) == 1, "Missing or ambiguous Lares session. Start a new chat or use the remote CLI.")
    f = matches[0] / "session.v4.jsonl.zstd"
    require(
        f.resolve() == f and f.is_file() and f.stat().st_size < 8000000,
        "This session is unavailable. Start a fresh Lares chat or use the remote CLI.",
    )
    with subprocess.Popen(
        ["zstd", "-qdc", str(f)], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL
    ) as task:
        try:
            total = 0
            cards = {}
            for line in task.stdout:
                total += len(line)
                require(total <= 32000000, "Session too large")
                if not line.endswith(b"\n"):
                    break
                event = json.loads(line)
                kind = event.get("type")
                d = event.get("data", {})
                if kind == "user/message" and d.get("source", {}).get("kind") == "user":
                    yield "user", event["time"], "".join(
                        x.get("text", "") for x in d["content"] if x.get("type") == "text"
                    )
                elif kind == "tool/call" and d.get("name") == "ask_user_question":
                    cards[d["callId"]] = d
                elif kind == "tool/result":
                    message = d.get("message", {})
                    call = cards.pop(message.get("toolCallId"), None)
                    if call:
                        yield "card", event["time"], read_card(call, message)
                        continue
                    yield "result", event["time"], str(d.get("message", {}).get("content", ""))
                elif kind == "turn/end":
                    yield "end", event["time"], d.get("reason", {}).get("kind", "")
        finally:
            if task.poll() is None:
                task.terminate()


def norm(text):
    return re.sub(r'[\s“”「」《》"‘’]+', "", unicodedata.normalize("NFKC", text).casefold()).rstrip(
        "。.!！"
    )


YES = r"(?:确认|同意|可以|确定|是的|yes|confirm|开始|请开始|现在开始)(?:迁移|回退|恢复|回滚|执行|继续)?"
FAMILIES = {"openclaw": r"openclaw|clawdbot|龙虾", "hermes": r"hermes(?:agent)?|赫尔墨斯"}
OLD = r"旧版|老版|旧的|老的|一代|1代|1\.x"
NEW = r"新版|新版本|新的|二代|2代|2\.x"
BACK = r"回退|撤销|回滚|还原|退回|恢复到|rollback|undo|restore"
MOVE = r"迁移|迁到|迁往|转移|搬到|搬家|导入|migrat|transfer|move|升级.{0,10}数据"
FORBID = r"(?<!分)(?<!识)(?<!区)别|暂缓|不要|取消|先不|不想|不迁|不回|不开始|不执行|不确认|暂停|停止|等等|等一下|稍后|如果|能否|是否|怎么|如何|为什么|能不能|可以吗|吗|[?？]|cancel|don.t|donot"


def classify(text, app):
    s = norm(text)
    require(not re.search(FORBID, s), "Question or cancellation. Stop and clarify.")
    families = [a for a, aliases in FAMILIES.items() if re.search(aliases, s)]
    require(families == [app], "Ambiguous or incorrect app. Ask the user.")
    back = bool(re.search(BACK, s))
    if back:
        require("迁移到" not in s or "之前" in s, "Conflicting operations")
        return "rollback"
    require(re.search(MOVE, s), "Ask whether the user wants data migration.")
    # Match complete labels first. The new display name was formerly the source.
    title, previous = map(norm, PREVIOUS_TITLES)
    source, target, *_ = next(iter(PAIRS.values()))
    for legacy in LEGACY_TITLES:
        s = s.replace(norm(legacy), "旧版")
    s = s.replace(title + "(" + source + ")", "旧版")
    s = s.replace(previous, "新版").replace(title + "(" + target + ")", "新版")
    if source != title:
        s = s.replace(source, "旧版")
    if "旧版" in s:
        s = s.replace(title, "新版")
    elif "新版" in s and not re.search(OLD, s):
        s = s.replace(title, "旧版")
    s = re.sub("(?:" + FAMILIES[app] + r")2(?!\d)", "新版", s)
    old, new = re.search(OLD, s), re.search(NEW, s)
    require(not (new and old and new.start() < old.start()), "Reverse direction is unsupported.")
    require(
        not re.search("(?:迁移到|迁到|搬到|转移到|导入)(?:" + OLD + ")", s),
        "Reverse direction is unsupported.",
    )
    return "migrate"


def read_card(call, message):
    require(message.get("role") == "tool" and not message.get("isError"), "Unanswered card. Stop.")
    questions = json.loads(call["arguments"])["questions"]
    data = json.loads("".join(x["text"] for x in message["content"] if x.get("type") == "text"))
    answers = data["answers"]
    require(
        len(answers) == len(questions) and {r["id"] for r in answers} == {r["id"] for r in questions},
        "Invalid answer batch.",
    )
    labels = []
    for q in questions:
        answer = next(r for r in answers if r["id"] == q["id"])
        selected = answer.get("selected", [])
        custom = answer.get("custom", "").strip()
        require(len(selected) + int(bool(custom)) == 1, "Select one option only.")
        if selected:
            require(selected[0] in [opt["label"] for opt in q["options"]], "Unknown card answer.")
        question = norm(q["id"] + " " + q.get("header", ""))
        role = (
            "src"
            if re.search("source|src|来源|源应用|旧版", question)
            else ("dst" if re.search("target|dest|dst|目标|新版", question) else "")
        )
        labels.append((role, custom or selected[0]))
    return labels


def user_request(history, action, app):
    users = [(t, norm(s)) for k, t, s in history if k == "user"]
    require(users, "No user request")
    last = users[-1][1]
    confirmed = bool(re.fullmatch(YES, last))
    if confirmed:
        require(
            not (
                "迁移" in last
                and action == "rollback"
                or re.search("回退|恢复|回滚", last)
                and action == "migrate"
            ),
            "Wrong confirmation action",
        )
    direct = list(users)
    while direct and re.fullmatch(YES, direct[-1][1]):
        direct.pop()
    require(direct, "Missing request")
    message = direct[-1][1]
    require(not re.search(FORBID, message), "Cancelled or unclear. Stop.")
    if not re.search(MOVE + "|" + BACK, message):
        require(len(direct) > 1 and "→" in message, "Repeat the migration request with the app name.")
        original = direct[-2][1]
    else:
        original = message
    require(classify(original, app) == action, "Wrong operation")

    return users, confirmed, message, original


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
    print("MARKET VERIFIED: titles, IDs, versions, sources and SHA-256")
    return [actual, selected]


def selected_app(label, old, new):
    # Prefer a standalone ID, then an exact display name. Never match a clone by prefix.
    value = unicodedata.normalize("NFKC", label).strip()
    matches = set()
    for app in (old, new):
        if re.search(r"(?<![\w-])" + re.escape(app) + r"(?![\w-])", value):
            matches.add(app)
    require(len(matches) <= 1, "Select a single app per field. Check both IDs.")
    if matches:
        return next(iter(matches))
    # Bare "Hermes Agent" is ambiguous during rollout. Require IDs in that case.
    if norm(value) in {norm(title) for title in LEGACY_TITLES}:
        return old
    if norm(value) == norm(PREVIOUS_TITLES[1]):
        return new
    return None


def requested_pair(history, users, confirmed, action, old, new):
    first, text = next(row for row in reversed(users) if not re.fullmatch(YES, row[1]))
    choices = set()
    for kind, when, batch in history:
        if kind != "card" or when <= first:
            continue
        require(not confirmed or when < users[-1][0], "Selection changed. Start a new preview.")
        for role, label in batch:
            require(
                not re.search(
                    FORBID + "|全选|全部|都迁移|两个都|合并|跳过|都不|其他|均不|both", norm(label)
                ),
                "Cancelled or ambiguous. Choose only one source and destination.",
            )
            key = selected_app(label, old, new)
            if role or key:
                require(
                    key and (not role or key == {"src": old, "dst": new}[role]),
                    "Wrong selection or direction. Select "
                    + old
                    + " as the source and "
                    + new
                    + " as the destination. Clones are unsupported.",
                )
                choices.add(key)
            else:
                require(
                    not re.search("openclaw|clawdbot|hermes|龙虾", norm(label)),
                    "Unrecognized app. Select the original apps by ID.",
                )
    if choices:
        return new in choices and (old in choices or action == "rollback")
    # Ambiguous bare names require an explicit pair or a selection card.
    if re.search(r"克隆|副本|clone|copy", text):
        return False
    title, previous = map(norm, PREVIOUS_TITLES)
    if text in (norm(old + "→" + new), title + "→" + previous):
        return True
    for legacy in LEGACY_TITLES:
        if text == norm(legacy) + "→" + title:
            return True
    if "→" in text:
        return False
    if action == "rollback":
        return previous in text or title + "(" + new + ")" in text
    if any(norm(t) in text for t in LEGACY_TITLES):
        return False
    return previous in text and title in text.replace(previous, "")


def approval(action, identity, result, receipt, pending):
    history = list(events())
    users, confirmed, _, _ = user_request(history, action, next(iter(PAIRS)))
    (old, source, *_), (new, target, *_) = identity[1]
    if not requested_pair(history, users, confirmed, action, old, new):
        print(
            "SELECT_SOURCE. No changes. Offer only the installed originals in single-select cards with their exact IDs, or ask for this exact text:",
            old + "→" + new,
        )
        print(
            "Source:",
            source,
            old,
            "Target:",
            target,
            new,
            ". Repeat the verified preview after selection. Never treat a selection as consent.",
        )
        return False
    key = [identity, action, result, receipt, pending]
    plan = "PLAN-" + hashlib.sha256(json.dumps(key, sort_keys=True).encode()).hexdigest()[:20]
    preview = closed = card = 0
    for kind, when, text in history:
        if kind == "result" and "AWAITING_USER_CONFIRMATION " + plan in text:
            preview = when
        if kind == "end":
            closed = when if text == "completed" else 0
        if kind == "card":
            card = when
        require(
            not (kind == "result" and "APPROVED " + plan in text),
            "Already executed. Check status before a new request.",
        )
    now = int(time.time() * 1000)
    if (
        confirmed
        and len(users) >= 2
        and card < preview
        and users[-2][0] < preview <= closed < users[-1][0]
        and 0 <= now - preview < 600000
    ):
        print("APPROVED " + plan, flush=True)
        return True
    if confirmed:
        print(
            "Confirmation expired or plan changed. Show this new preview and request fresh confirmation."
        )
    print("AWAITING_USER_CONFIRMATION", plan)
    print(source, old, "->", target, new, action)
    print(
        "No changes yet. Name both apps. Both stop. The new app starts on success. The old app stays stopped to prevent duplicate replies and scheduled jobs. Its data stays intact."
    )
    print(
        "Replace target and keep a rollback copy. Model keys and channel settings may transfer."
        if action == "migrate"
        else "Restore the pre-import target and archive changes made since migration."
    )
    print(
        "No independent backup is created. Temporary ZIPs are not backups. Ask the user to back up both apps first."
    )
    print(
        "End this turn. Wait for a separate text reply (开始, 确认, yes or confirm) within 10 minutes. Then repeat this verified command. Cards never authorize a change."
    )
    return False


def lares_runtime():
    return "DSH_SESSION_ID" in os.environ or Path("/data/lares/dsh-home").is_dir()


def interactive_required():
    require(
        sys.stdin and sys.stdout and sys.stdin.isatty() and sys.stdout.isatty(),
        "Interactive terminal required. No changes made.",
    )


def consent(action, identity, result, receipt, pending):
    if lares_runtime():
        return approval(action, identity, result, receipt, pending)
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
    return True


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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("app", choices=PAIRS)
    parser.add_argument("action", choices=["status", "migrate", "rollback"])
    args = parser.parse_args()
    old, new, folder, kind = PAIRS[args.app]
    if args.action != "status" and not lares_runtime():
        interactive_required()
    root = f"drive/Data/{new}/"
    box = root + "migration/"
    profiles = root + "agent/"
    request = box + "import.request"
    if args.action == "status":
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
    report(status, pending)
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
            args.action == "rollback"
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
    if args.action == "rollback":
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
            history_check(old, folder)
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
    if not consent(args.action, identity, result, receipt, pending):
        return
    require(
        identity == verify_pair(old, new) and before == snapshot_state(box, profiles),
        "Apps or transfer files changed. Check status and request a new preview.",
    )
    if status == "IMPORTED":
        progress("verify previous import")
        finish(box, receipt, pending)
        if args.action == "migrate":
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
    if args.action == "rollback":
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
    if lares_runtime():
        print(
            "Explain to the user why the old app is stopped, how to switch back and that no independent backup was created."
        )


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
