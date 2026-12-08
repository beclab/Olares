"""Supply the same immutable direct-auth images to the online and offline installers."""

import json
import os
from pathlib import Path
import re
import sys


def release_images():
    components = ("auth", "envoy-gateway", "app-service", "bfl", "l4-bfl-proxy")
    lock = Path(__file__).with_suffix(".json")
    try:
        images = json.loads(lock.read_text())
    except FileNotFoundError:
        images = {
            name: os.environ.get("OLARES_" + name.upper().replace("-", "_") + "_IMAGE", "")
            for name in components
        }
    if not isinstance(images, dict) or set(images) != set(components):
        sys.exit(f"{lock.name} must specify exactly {', '.join(components)}")
    for component, image in images.items():
        if not isinstance(image, str) or not re.fullmatch(r"beclab/" + component + r"@sha256:[0-9a-f]{64}", image):
            sys.exit(f"{component} requires beclab/{component}@sha256:<64 lowercase hex characters>")
    return images


def stage(base, images):
    framework = base / "os-framework"
    files = [
        (framework / "templates/deploy/eg-control-plane.yaml", "envoy-gateway", 3),
        (framework / "templates/deploy/appservice_deploy.yaml", "app-service", 1),
        (base / "launcher/templates/bfl_deploy.yaml", "bfl", 1),
        (base / "launcher/l4-proxy-release.yaml", "l4-bfl-proxy", 1),
    ]
    controller = Path(__file__).resolve().parents[1] / "cli/pkg/bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml"
    manifest, count = re.subn(r"(?m)^( +image: )beclab/app-service(?::[\w.-]+|@sha256:[0-9a-f]{64})$", lambda m: m[1]+images["app-service"], controller.read_text())
    if count != 1:
        sys.exit("expected one unified traffic controller image")
    outputs = {base / "network-policy-controller.yaml": manifest}
    for path, component, count in files:
        pattern = rf"(?m)^(\s*(?:image|name):\s+)beclab/{component}(?::[\w.-]+|@sha256:[0-9a-f]{{64}})\s*$"
        content, n = re.subn(pattern, lambda m: m[1]+images[component], path.read_text())
        if n != count:
            sys.exit(f"expected {count} {component} pins in {path}, found {n}")
        outputs[path] = content
    values = framework / "values.yaml"
    text = re.sub(r"(?m)^directAuthImage:.*\n?", "", values.read_text())
    outputs[values] = text.rstrip() + "\ndirectAuthImage: " + images["auth"] + "\n"
    for path, content in outputs.items():
        path.write_text(content)


def manifest(path, images):
    lines = path.read_text().splitlines()
    repos = {f"beclab/{key}" for key in images if key != "auth"}
    kept = {line for line in lines if re.split(r"[:@]", line, maxsplit=1)[0] not in repos}
    path.write_text("\n".join(sorted(kept | set(images.values()))) + "\n")


if __name__ == "__main__":
    images = release_images()
    if sys.argv[1:] == ["validate"]:
        pass
    elif len(sys.argv) == 3 and sys.argv[1] == "stage":
        stage(Path(sys.argv[2]), images)
    elif len(sys.argv) == 3 and sys.argv[1] == "manifest":
        manifest(Path(sys.argv[2]), images)
    else:
        sys.exit("expected validate, stage <wizard/config>, or manifest <images.mf>")
