"""Verify the reviewed traffic release using only the packaging host's stdlib.

After editing services, use --refresh SOURCE_COMMIT to regenerate the index,
manifest and CLI pin for review. Package builds never refresh the pin.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import sys
import shutil


REPO = Path(__file__).resolve().parents[1]
SOURCE = REPO / "build/base-package/wizard/config/traffic-policy"
PIN = REPO / "cli/pkg/bootstrap/trafficpolicy/releasefiles/manifest.sha256"
LIMIT = 1 << 20
VERSION = "traffic.olares.io/v1alpha1"


def check(ok, message):
    if not ok:
        raise ValueError(message)


def sha(raw):
    return "sha256:" + hashlib.sha256(raw).hexdigest()


def unique(rows):
    obj = dict(rows)
    check(len(obj) == len(rows), "duplicate policy field")
    return obj


def read(path, limit=LIMIT):
    check(not path.is_symlink() and path.is_file(), f"expected regular file {path}")
    with path.open("rb") as f:
        raw = f.read(limit + 1)
    check(len(raw) <= limit, f"{path} exceeds {limit} bytes")
    if len(raw) >= limit * .8:
        print(f"warning: {path} occupies {len(raw)} bytes", file=sys.stderr)
    return raw


def encode(value):
    return (json.dumps(value, sort_keys=True, indent=2, ensure_ascii=False) + "\n").encode()


def spec_digest(value):
    # Match Go encoding/json for the allowed string, integer and boolean values.
    text = json.dumps(value, sort_keys=True, separators=(",", ":"), ensure_ascii=False)
    for ch in "&<>\u2028\u2029":
        text = text.replace(ch, "\\u%04x" % ord(ch))
    return sha(text.encode())


def verify(directory, refresh=None):
    services = directory / "services"
    for path in (directory, services):
        check(path.is_dir() and not path.is_symlink(), f"invalid policy directory {path}")
    files = sorted(services.iterdir(), key=lambda p: p.stem)
    check(0 < len(files) <= 64, "invalid number of traffic services")
    manifest = directory / "manifest.json"
    root = directory / "platform.yaml"
    check(not manifest.is_symlink() and not root.is_symlink(), "invalid traffic release links")
    check(set(directory.iterdir()) <= {root, services, manifest}, "unexpected traffic release files")
    source = refresh
    if not refresh:
        data = read(manifest, 65536)
        check(read(PIN, 128) == (sha(data) + "\n").encode(), "unreviewed traffic manifest")
        source = json.loads(data, object_pairs_hook=unique)["sourceCommit"]
    check(re.fullmatch("[0-9a-f]{40}", source), "expected full policy source commit")
    inventory = []
    references = []
    for path in files + [root]:
        if path == root:
            name, kind = "platform", "PlatformTrafficPolicy"
            spec = {"defaultDeny": True, "services": references}
            if refresh:
                root.write_bytes(encode({"kind": kind, "apiVersion": VERSION,
                                         "metadata": {"name": name}, "spec": spec}))
        else:
            service = path.stem
            check(re.fullmatch("[a-z][a-z0-9-]{0,39}", service)
                  and service != "root" and path.name == service + ".yaml",
                  f"unexpected traffic file {path}")
            name, kind = service + "-v1", "ServiceTrafficPolicy"
        raw = read(path)
        doc = json.loads(raw.decode("utf-8"), object_pairs_hook=unique)
        if path != root:
            spec = doc["spec"]
            check(set(spec) == {"service", "rules"} and spec["service"] == service,
                  f"invalid receiver {name}")
            references.append({"name": name, "service": service, "digest": spec_digest(spec)})
        check(doc == {"kind": kind, "apiVersion": VERSION, "metadata": {"name": name},
                      "spec": spec}, f"invalid policy or stale index {path}")
        inventory.append({"path": path.relative_to(directory).as_posix(), "kind": kind,
                          "name": name, "bytes": len(raw), "sha256": sha(raw),
                          "specDigest": spec_digest(spec)})
    check(sum(d["bytes"] for d in inventory) <= 8 * LIMIT, "oversized traffic release")
    expected = encode({"compiler": VERSION, "sourceCommit": source, "files": inventory})
    if refresh:
        manifest.write_bytes(expected)
        PIN.write_text(sha(expected) + "\n")
    else:
        check(expected == data, "traffic release does not match reviewed inventory")


def publish(dist):
    verify(SOURCE)
    target = dist / "wizard/config/traffic-policy"
    for folder in (dist / "wizard", target.parent, target):
        check(not folder.is_symlink(), f"unsafe packaging path {folder}")
    check(target.resolve() != SOURCE.resolve(), "cannot replace the source directory")
    # Replace only the generated inventory. Merging with a previous build
    # would preserve retired services that are absent from this release.
    if target.exists():
        shutil.rmtree(target)
    shutil.copytree(SOURCE, target)
    verify(target)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--refresh", metavar="SOURCE_COMMIT")
    mode.add_argument("--check", type=Path)
    mode.add_argument("--publish", type=Path)
    args = parser.parse_args()
    try:
        if args.publish:
            publish(args.publish)
        else:
            verify(args.check or SOURCE, args.refresh)
    except (OSError, ValueError, TypeError, KeyError) as error:
        raise SystemExit(f"invalid traffic release: {error}") from error
