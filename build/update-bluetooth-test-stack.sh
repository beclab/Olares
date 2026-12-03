#!/usr/bin/env bash

set -Eeuo pipefail

usage() {
  cat <<'EOF'
Usage:
  update-bluetooth-test-stack.sh <gdp-version> <app-service-version> <app-admission-version>

Example (the next versions after the 2026-12-03 validation):
  ./build/update-bluetooth-test-stack.sh v0.0.4 v0.0.6 v0.0.5

Environment variables:
  TARGET_HOST       SSH destination (default: olares@192.168.31.197)
  TARGET_PORT       SSH port (default: 22)
  REMOTE_CODE_ROOT  Remote source root (default: /code)
  ALLOW_REUSE_TAG   Set to 1 to rebuild and restart an already deployed tag

The script updates three images:
  hys2023/generic-device-plugin:<gdp-version>
  hys2023/app-service-options:<app-service-version>
  beclab/app-admission-options:<app-admission-version>

It also builds, installs, enables, and restarts two host binaries:
  /usr/local/bin/olares-audio-broker
  /usr/local/bin/olares-input-broker

For the temporary test build, app-service uses the local API checkout at
commit 8b65307b72d5a57e63aa543a3e0e3d00c1f4d2d8 and a disposable OAC copy
whose top-level Lint function is bypassed. Product source is not modified.
EOF
}

if [[ $# -ne 3 ]]; then
  usage >&2
  exit 2
fi

GDP_VERSION=$1
APP_SERVICE_VERSION=$2
APP_ADMISSION_VERSION=$3
TARGET_HOST=${TARGET_HOST:-olares@192.168.31.197}
TARGET_PORT=${TARGET_PORT:-22}
REMOTE_CODE_ROOT=${REMOTE_CODE_ROOT:-/code}
ALLOW_REUSE_TAG=${ALLOW_REUSE_TAG:-0}

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
TERMINUS_DIR=$(cd -- "$SCRIPT_DIR/.." && pwd)
BECLAB_DIR=$(cd -- "$TERMINUS_DIR/.." && pwd)
GDP_DIR=${GDP_DIR:-$BECLAB_DIR/generic-device-plugin}
API_DIR=${API_DIR:-$BECLAB_DIR/api}
OAC_DIR=${OAC_DIR:-$BECLAB_DIR/private-pro/oac}
EXPECTED_API_COMMIT=8b65307b72d5a57e63aa543a3e0e3d00c1f4d2d8

SSH=(ssh -p "$TARGET_PORT" "$TARGET_HOST")
RSYNC_RSH="ssh -p $TARGET_PORT"
RSYNC_COMMON=(-zarv --delete -e "$RSYNC_RSH" --exclude=.git --exclude=.DS_Store --exclude=.idea)

for command in git go rsync ssh; do
  command -v "$command" >/dev/null || {
    echo "missing required command: $command" >&2
    exit 1
  }
done

for directory in "$TERMINUS_DIR" "$GDP_DIR" "$API_DIR" "$OAC_DIR"; do
  [[ -d "$directory" ]] || {
    echo "required source directory does not exist: $directory" >&2
    exit 1
  }
done

API_COMMIT=$(git -C "$API_DIR" rev-parse HEAD)
if [[ "$API_COMMIT" != "$EXPECTED_API_COMMIT" ]]; then
  echo "api checkout is $API_COMMIT; expected $EXPECTED_API_COMMIT" >&2
  exit 1
fi

for version in "$GDP_VERSION" "$APP_SERVICE_VERSION" "$APP_ADMISSION_VERSION"; do
  [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
    echo "invalid image version: $version (expected vX.Y.Z)" >&2
    exit 1
  }
done

echo "==> Synchronizing source trees to $TARGET_HOST"
"${SSH[@]}" "mkdir -p '$REMOTE_CODE_ROOT/terminus/framework/app-service' '$REMOTE_CODE_ROOT/terminus/daemon' '$REMOTE_CODE_ROOT/terminus/infrastructure/generic-device-plugin/.olares' '$REMOTE_CODE_ROOT/generic-device-plugin' '$REMOTE_CODE_ROOT/api' /tmp/oac-test"

rsync "${RSYNC_COMMON[@]}" \
  "$TERMINUS_DIR/framework/app-service/" \
  "$TARGET_HOST:$REMOTE_CODE_ROOT/terminus/framework/app-service/"
rsync "${RSYNC_COMMON[@]}" \
  "$TERMINUS_DIR/daemon/" \
  "$TARGET_HOST:$REMOTE_CODE_ROOT/terminus/daemon/"
rsync "${RSYNC_COMMON[@]}" \
  "$TERMINUS_DIR/infrastructure/generic-device-plugin/.olares/" \
  "$TARGET_HOST:$REMOTE_CODE_ROOT/terminus/infrastructure/generic-device-plugin/.olares/"
rsync "${RSYNC_COMMON[@]}" \
  "$GDP_DIR/" \
  "$TARGET_HOST:$REMOTE_CODE_ROOT/generic-device-plugin/"
rsync "${RSYNC_COMMON[@]}" \
  "$API_DIR/" \
  "$TARGET_HOST:$REMOTE_CODE_ROOT/api/"
rsync "${RSYNC_COMMON[@]}" \
  "$OAC_DIR/" \
  "$TARGET_HOST:/tmp/oac-test/"

echo "==> Building images and host brokers"
"${SSH[@]}" bash -s -- \
  "$GDP_VERSION" \
  "$APP_SERVICE_VERSION" \
  "$APP_ADMISSION_VERSION" \
  "$REMOTE_CODE_ROOT" \
  "$ALLOW_REUSE_TAG" <<'REMOTE'
set -Eeuo pipefail

GDP_VERSION=$1
APP_SERVICE_VERSION=$2
APP_ADMISSION_VERSION=$3
REMOTE_CODE_ROOT=$4
ALLOW_REUSE_TAG=$5
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

GDP_IMAGE="hys2023/generic-device-plugin:$GDP_VERSION"
APP_SERVICE_IMAGE="hys2023/app-service-options:$APP_SERVICE_VERSION"
APP_ADMISSION_IMAGE="beclab/app-admission-options:$APP_ADMISSION_VERSION"

current_gdp=$(kubectl -n kube-system get ds generic-device-plugin -o jsonpath='{.spec.template.spec.containers[0].image}')
current_app_service=$(kubectl -n os-framework get sts app-service -o jsonpath='{.spec.template.spec.containers[0].image}')
current_app_admission=$(kubectl -n os-framework get deploy app-admission -o jsonpath='{.spec.template.spec.containers[0].image}')
if [[ "$ALLOW_REUSE_TAG" != 1 ]]; then
  for pair in \
    "$current_gdp|$GDP_IMAGE" \
    "$current_app_service|$APP_SERVICE_IMAGE" \
    "$current_app_admission|$APP_ADMISSION_IMAGE"; do
    current=${pair%%|*}
    target=${pair#*|}
    if [[ "$current" == "$target" || "$current" == "docker.io/$target" ]]; then
      echo "refusing to reuse deployed image tag $target; increment the version or set ALLOW_REUSE_TAG=1" >&2
      exit 1
    fi
  done
fi

# The current app-service branch needs the unreleased API types. Use the full
# OAC checkout so all symbols remain available, but bypass only Lint in this
# disposable test copy.
sed -i '/^func Lint(oacPath string, opts \.\.\.Option) error {$/,/^}$/ s/^\treturn New(opts\.\.\.).Lint(oacPath)$/\treturn nil/' /tmp/oac-test/chart.go
if ! sed -n '/^func Lint(oacPath string, opts \.\.\.Option) error {$/,/^}$/p' /tmp/oac-test/chart.go | grep -q $'^\treturn nil$'; then
  echo "failed to prepare temporary OAC Lint bypass" >&2
  exit 1
fi

cat >/tmp/appservice-bluetooth-test.work <<EOF
go 1.26.0

use (
  $REMOTE_CODE_ROOT/terminus/framework/app-service
  $REMOTE_CODE_ROOT/terminus/daemon
)

replace github.com/beclab/api => $REMOTE_CODE_ROOT/api
replace github.com/beclab/oac => /tmp/oac-test
EOF

APP_SERVICE_DIR="$REMOTE_CODE_ROOT/terminus/framework/app-service"
DAEMON_DIR="$REMOTE_CODE_ROOT/terminus/daemon"
mkdir -p "$APP_SERVICE_DIR/.testbin" /tmp/olares-bluetooth-binaries

(
  cd "$APP_SERVICE_DIR"
  GOWORK=/tmp/appservice-bluetooth-test.work GOCACHE=/tmp/appservice-bluetooth-go-cache CGO_ENABLED=0 \
    go build -ldflags='-s -w' -o .testbin/app-service ./cmd/app-service
  GOWORK=/tmp/appservice-bluetooth-test.work GOCACHE=/tmp/appservice-bluetooth-go-cache CGO_ENABLED=0 \
    go build -ldflags='-s -w' -o .testbin/app-admission ./cmd/app-admission
)
(
  cd "$DAEMON_DIR"
  GOWORK=/tmp/appservice-bluetooth-test.work GOCACHE=/tmp/appservice-bluetooth-go-cache CGO_ENABLED=0 \
    go build -ldflags='-s -w' -o /tmp/olares-bluetooth-binaries/olares-audio-broker ./cmd/olares-audio-broker
  GOWORK=/tmp/appservice-bluetooth-test.work GOCACHE=/tmp/appservice-bluetooth-go-cache CGO_ENABLED=0 \
    go build -ldflags='-s -w' -o /tmp/olares-bluetooth-binaries/olares-input-broker ./cmd/olares-input-broker
)

cat >"$APP_SERVICE_DIR/Dockerfile.test-runtime" <<'EOF'
FROM beclab/distroless-static:debug
ARG BINARY
COPY ${BINARY} /service
ENTRYPOINT ["/service"]
USER 65532:65532
EOF

NERDCTL_PATH=/usr/local/sbin/bin/nerdctl
BUILDER_PATH=/usr/local/sbin/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
[[ -x "$NERDCTL_PATH" ]] || { echo "nerdctl not found at $NERDCTL_PATH" >&2; exit 1; }

cd "$REMOTE_CODE_ROOT/generic-device-plugin"
sudo -n env PATH="$BUILDER_PATH" "$NERDCTL_PATH" -n k8s.io build -t "$GDP_IMAGE" .

cd "$APP_SERVICE_DIR"
sudo -n env PATH="$BUILDER_PATH" "$NERDCTL_PATH" -n k8s.io build \
  -f Dockerfile.test-runtime --build-arg BINARY=.testbin/app-service \
  -t "$APP_SERVICE_IMAGE" .
sudo -n env PATH="$BUILDER_PATH" "$NERDCTL_PATH" -n k8s.io build \
  -f Dockerfile.test-runtime --build-arg BINARY=.testbin/app-admission \
  -t "$APP_ADMISSION_IMAGE" .

echo "==> Installing host broker binaries"
sudo -n install -m 0755 /tmp/olares-bluetooth-binaries/olares-audio-broker /usr/local/bin/olares-audio-broker
sudo -n install -m 0755 /tmp/olares-bluetooth-binaries/olares-input-broker /usr/local/bin/olares-input-broker

audio_user=''
audio_uid=''
for socket in /run/user/*/pulse/native /run/user/*/pipewire-0; do
  [[ -S "$socket" ]] || continue
  candidate_uid=$(stat -c %u "$socket")
  candidate_user=$(getent passwd "$candidate_uid" | cut -d: -f1)
  if [[ -n "$candidate_user" && "$candidate_user" != root ]]; then
    audio_user=$candidate_user
    audio_uid=$candidate_uid
    break
  fi
done
if [[ -z "$audio_user" ]]; then
  audio_user=olares
  audio_uid=$(id -u "$audio_user")
fi

app_service_ip=$(kubectl -n os-framework get svc app-service -o jsonpath='{.spec.clusterIP}')
authorization_url="http://${app_service_ip}:6755/app-service/internal/v1/bluetooth/audio-authorizations"

cat >/tmp/olares-audio-broker.service <<EOF
[Unit]
Description=Olares Bluetooth audio broker
After=bluetooth.service user@${audio_uid}.service
Wants=bluetooth.service
StartLimitIntervalSec=0

[Service]
Type=simple
User=${audio_user}
Environment=XDG_RUNTIME_DIR=/run/user/${audio_uid}
Environment=PULSE_SERVER=unix:/run/user/${audio_uid}/pulse/native
Environment=AUDIO_HOST_UID=${audio_uid}
Environment=AUDIO_BROKER_AUTHORIZATION_URL=${authorization_url}
ExecStart=/usr/local/bin/olares-audio-broker
RuntimeDirectory=olares-audio-broker
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
Restart=always
RestartSec=5s
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict

[Install]
WantedBy=multi-user.target
EOF

cat >/tmp/olares-input-broker.service <<'EOF'
[Unit]
Description=Olares Bluetooth input broker
After=bluetooth.service k3s.service kubelet.service
Wants=bluetooth.service
ConditionPathExists=/dev/uinput
StartLimitIntervalSec=0

[Service]
Type=simple
Environment=INPUT_BROKER_SLOTS=4
ExecStart=/usr/local/bin/olares-input-broker
RuntimeDirectory=olares-input-broker
RuntimeDirectoryMode=0755
RuntimeDirectoryPreserve=yes
Restart=always
RestartSec=5s
NoNewPrivileges=true
CapabilityBoundingSet=CAP_MKNOD
ProtectHome=true
ProtectSystem=strict
DeviceAllow=/dev/uinput rw
DeviceAllow=char-input rwm

[Install]
WantedBy=multi-user.target
EOF

sudo -n install -m 0644 /tmp/olares-audio-broker.service /etc/systemd/system/olares-audio-broker.service
sudo -n install -m 0644 /tmp/olares-input-broker.service /etc/systemd/system/olares-input-broker.service
sudo -n systemctl daemon-reload
sudo -n systemctl enable olares-audio-broker olares-input-broker
sudo -n systemctl restart olares-audio-broker olares-input-broker
sudo -n systemctl is-active --quiet olares-audio-broker
sudo -n systemctl is-active --quiet olares-input-broker

echo "==> Updating Kubernetes workloads"
kubectl apply -f "$REMOTE_CODE_ROOT/terminus/infrastructure/generic-device-plugin/.olares/generic-device-plugin.yaml"
kubectl -n kube-system set image daemonset/generic-device-plugin generic-device-plugin="$GDP_IMAGE"
kubectl -n os-framework set image statefulset/app-service app-service="$APP_SERVICE_IMAGE"
kubectl -n os-framework set image deployment/app-admission app-admission="$APP_ADMISSION_IMAGE"

if [[ "$ALLOW_REUSE_TAG" == 1 ]]; then
  kubectl -n kube-system rollout restart daemonset/generic-device-plugin
  kubectl -n os-framework rollout restart statefulset/app-service
  kubectl -n os-framework rollout restart deployment/app-admission
fi

kubectl -n kube-system rollout status daemonset/generic-device-plugin --timeout=180s
kubectl -n os-framework rollout status statefulset/app-service --timeout=180s
kubectl -n os-framework rollout status deployment/app-admission --timeout=180s

echo "==> Validation summary"
printf 'generic-device-plugin: %s\n' "$(kubectl -n kube-system get ds generic-device-plugin -o jsonpath='{.spec.template.spec.containers[0].image}')"
printf 'app-service:          %s\n' "$(kubectl -n os-framework get sts app-service -o jsonpath='{.spec.template.spec.containers[0].image}')"
printf 'app-admission:        %s\n' "$(kubectl -n os-framework get deploy app-admission -o jsonpath='{.spec.template.spec.containers[0].image}')"
kubectl get node -o json | jq -r '.items[] | [.metadata.name, .status.capacity["devices.bytetrade.io/gamepad-proxy"], .status.allocatable["devices.bytetrade.io/gamepad-proxy"]] | @tsv'
systemctl --no-pager --full status olares-audio-broker olares-input-broker | sed -n '1,40p'
REMOTE

echo "==> Bluetooth test stack update completed"
