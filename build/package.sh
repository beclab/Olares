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

if [ ! -d ${DIST} ]; then
    mkdir -p ${DIST}
    cp -rf ${BUILD_TEMPLATE}/* ${DIST}/.
    cp -rf ${BUILD_TEMPLATE}/.env ${DIST}/.
    cp -rf ${BUILD_TEMPLATE}/wizard/config/os-chart-template ${DIST}/wizard/config/os-framework
    cp -rf ${BUILD_TEMPLATE}/wizard/config/os-chart-template ${DIST}/wizard/config/os-platform
    rm -rf ${DIST}/wizard/config/os-chart-template
fi

# Refresh generated grant directories so incremental builds cannot retain
# permissions from removed components or superseded built-in declarations.
traffic_chart=wizard/config/traffic-policy-controller
if [[ "$BUILD_TEMPLATE/$traffic_chart" -ef "$DIST/$traffic_chart" ]]; then
    echo "Package output cannot replace the traffic chart source" >&2
    exit 1
fi
rm -rf -- "$DIST/$traffic_chart/components" "$DIST/$traffic_chart/builtin"
mkdir -p "$DIST/$traffic_chart"
cp -R "$BUILD_TEMPLATE/$traffic_chart/." "$DIST/$traffic_chart/"

APP_DIST=${DIST}/wizard/config/apps
SETTINGS_DIST=${DIST}/wizard/config/settings/templates
CRD_DIST=${SETTINGS_DIST}/crds
mkdir -p ${APP_DIST}
mkdir -p ${CRD_DIST}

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

        # package cluster crd to install wizard's system chart
        crd_path="${app}/config/cluster/crds"
        if [ -d ${crd_path} ]; then
            ls ${crd_path} | while read crd; do
                run_cmd "cp -rf ${crd_path}/${crd} ${CRD_DIST}"
            done
        fi

        # System components contribute declarations, never executable Helm templates.
        access_path="$app/config/cluster/access"
        if [ -d "$access_path" ]; then
            target="$DIST/$traffic_chart/components/${app%/.olares}"
            mkdir -p "$target"
            cp -R "$access_path/." "$target/"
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

echo "packaging linkerd ..."
LINKERD_CHART=framework/app-gateway/.olares/config/linkerd
mkdir -p "$DIST/wizard/config/linkerd"
cp -R "$LINKERD_CHART/." "$DIST/wizard/config/linkerd/"
# Unpacking over an old wizard must not restore a second owner.
ignore="$DIST/wizard/config/os-framework/.helmignore"
for template in "$LINKERD_CHART"/templates/linkerd-*.yaml; do
    legacy="templates/deploy/${template##*/}"
    grep -Fqx "$legacy" "$ignore" || printf '\n%s\n' "$legacy" >> "$ignore"
done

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
