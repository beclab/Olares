"""Refresh the literal Helm access catalog pins after reviewing builtin/*.yaml."""

import hashlib
import json
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[1]
CHART = ROOT / "build/base-package/wizard/config/traffic-policy-controller"
DEPLOY = ROOT / "framework/app-service/.olares/config/cluster/deploy"


def main():
    rules = {p.name: p.read_bytes().decode() for p in (CHART / "builtin").glob("*.yaml")}
    if not rules:
        raise SystemExit("Missing builtin/*.yaml")
    # Match Helm mustToJson and Go encoding/json, including HTML escaping.
    raw = json.dumps(rules, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    for char in "<>&\u2028\u2029":
        raw = raw.replace(char, "\\u%04x" % ord(char))
    pin = hashlib.sha256(raw.encode()).hexdigest()

    edits = {}
    for path, count in (
        (CHART / "templates/controller.yaml", 5),
        (DEPLOY / "appservice_deploy.yaml", 2),
        (DEPLOY / "appadmission_deploy.yaml", 2),
    ):
        current = path.read_text()
        updated, matches = re.subn(
            r'(?<=access-rules-)[0-9a-f]{64}\b|(?<=/etc/olares/access/)[0-9a-f]{64}(?=/builtin)'
            r'|(?<=mustToJson \| sha256sum\) ")[0-9a-f]{64}(?=")',
            pin, current,
        )
        if matches != count:
            raise SystemExit(f"Unexpected access catalog references in {path}")
        if updated != current:
            edits[path] = updated
    for path, content in edits.items():
        path.write_text(content)
    print(f"Access catalog {pin}, updated {len(edits)} manifests")


if __name__ == "__main__":
    main()
