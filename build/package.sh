#!/usr/bin/env bash



function run_cmd(){
    echo "$*"
    bash -c "$@"
}

PACKAGE_MODULE=("apps" "framework" "daemon" "infrastructure" "platform" "vendor")

BUILD_TEMPLATE="build/base-package"
DIST=${DIST_PATH:-".dist"}

echo ${DIST}

set -o pipefail
set -e

if [[ "$DIST" -ef "$BUILD_TEMPLATE" ]]; then
    echo "Package output cannot replace the build template" >&2
    exit 1
fi

if [ ! -d ${DIST} ]; then
    mkdir -p ${DIST}
    cp -rf ${BUILD_TEMPLATE}/* ${DIST}/.
    cp -rf ${BUILD_TEMPLATE}/.env ${DIST}/.
    cp -rf ${BUILD_TEMPLATE}/wizard/config/os-chart-template ${DIST}/wizard/config/os-framework
    cp -rf ${BUILD_TEMPLATE}/wizard/config/os-chart-template ${DIST}/wizard/config/os-platform
    rm -rf ${DIST}/wizard/config/os-chart-template
fi

APP_DIST=${DIST}/wizard/config/apps
SETTINGS_DIST=${DIST}/wizard/config/settings/templates
CRD_DIST=${SETTINGS_DIST}/crds
mkdir -p ${APP_DIST}
mkdir -p ${CRD_DIST}

# An incremental build must not keep grants from a removed module.
ACCESS_DIST="${DIST}/wizard/config/traffic-policy-controller/access"
for dir in "$DIST/wizard" "$DIST/wizard/config" "${ACCESS_DIST%/*}"; do
    [[ ! -L "$dir" ]] || { echo "Invalid chart output: $dir" >&2; exit 1; }
done
rm -rf -- "$ACCESS_DIST"

for mod in "${PACKAGE_MODULE[@]}";do
    echo "packaging ${mod} ..."
    SYSTEM_DIST=${DIST}/wizard/config/os-framework/templates
    if [ ${mod} == "platform" ]; then
        SYSTEM_DIST=${DIST}/wizard/config/os-platform/templates
    fi
    DEPLOY_DIST=${SYSTEM_DIST}/deploy
    mkdir -p ${DEPLOY_DIST}

    find ${mod} -type d -name .olares | while read app; do

        # package user app charts to install wizard
        chart_path="${app}/config/user/helm-charts"
        if [ -d ${chart_path} ]; then
            ls ${chart_path} | while read chart; do
                # Do not ship a retired chart's leftover Helm metadata.
                [ "$chart_path/$chart" != "framework/system-server/.olares/config/user/helm-charts/systemserver" ] || continue
                run_cmd "cp -rf ${chart_path}/${chart} ${APP_DIST}"
            done
        fi

        # Keep framework declarations as module-scoped data in the TPC chart.
        if [[ ! -L "$app/config" && ! -L "$app/config/cluster" && ! -L "$app/config/cluster/access" &&
              "$app" =~ ^framework/([^/]+)/\.olares$ ]]; then
            dst="$ACCESS_DIST/${BASH_REMATCH[1]}"
            for file in "$app"/config/cluster/access/*.yaml; do
                [[ -e "$file" || -L "$file" ]] || continue
                [[ -f "$file" && ! -L "$file" ]] || { echo "Invalid access file: $file" >&2; exit 1; }
                mkdir -p "$dst"
                cp "$file" "$dst/"
            done
        fi

        # package cluster crd to install wizard's system chart
        crd_path="${app}/config/cluster/crds"
        if [ -d ${crd_path} ]; then
            ls ${crd_path} | while read crd; do
                run_cmd "cp -rf ${crd_path}/${crd} ${CRD_DIST}"
            done
        fi

        # package cluster deployments to install wizard's system chart
        deploy_path="${app}/config/cluster/deploy"
        if [ -d ${deploy_path} ]; then
            ls ${deploy_path} | while read deploy; do
                run_cmd "cp -rf ${deploy_path}/${deploy} ${DEPLOY_DIST}"
            done
        fi

    done
done

run_cmd "cp -rf framework/app-service/.olares/config/traffic-policy-controller ${DIST}/wizard/config/"
run_cmd "cp -rf framework/app-gateway/.olares/config/linkerd ${DIST}/wizard/config/"

echo "packaging launcher ..."
run_cmd "cp -rf framework/bfl/.olares/config/launcher ${DIST}/wizard/config/"

echo "packaging gpu ..."
run_cmd "cp -rf infrastructure/gpu/.olares/config/gpu ${DIST}/wizard/config/"

echo "packaging generic-device-plugin ..."
run_cmd "mkdir -p ${DIST}/wizard/config/generic-device-plugin"
run_cmd "cp -rf infrastructure/generic-device-plugin/.olares/generic-device-plugin.yaml ${DIST}/wizard/config/generic-device-plugin/generic-device-plugin.yaml"

echo "packaging env config ..."
run_cmd "cp -rf build/system-env.yaml ${DIST}/system-env.yaml"
run_cmd "cp -rf build/user-env.yaml ${DIST}/user-env.yaml"

echo "packaging completed"
