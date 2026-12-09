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

# Release staging can be reused across checkouts. Refresh the early controller
# and retire the generated chart files that are no longer copied from source.
wizard_config="${DIST}/wizard/config"
rm -rf -- "${wizard_config}/network-bootstrap"
rm -f -- "${wizard_config}/settings/templates/network-bootstrap-owner.yaml" \
    "${wizard_config}/os-framework/templates/deploy/app-gateway-mesh-np-os-gateway.yaml" \
    "${wizard_config}/os-framework/templates/deploy/app-gateway-mesh-np-os-mesh.yaml" \
    "${wizard_config}/os-framework/templates/deploy/app-gateway-jwks-egress.yaml" \
    "${wizard_config}/os-framework/templates/deploy/appservice_api_mesh.yaml" \
    "${wizard_config}/os-framework/templates/deploy/auth_backend_http_mesh.yaml" \
    "${wizard_config}/os-framework/templates/deploy/files_backend_http_mesh.yaml" \
    "${wizard_config}/os-framework/templates/deploy/market_backend_mesh.yaml" \
    "${wizard_config}/os-framework/templates/deploy/vault_rpc_mesh.yaml" \
    "${wizard_config}/os-platform/templates/deploy/middleware_http_mesh.yaml" \
    "${wizard_config}/os-platform/templates/deploy/middleware_native_ingress.yaml"

APP_DIST=${DIST}/wizard/config/apps
SETTINGS_DIST=${DIST}/wizard/config/settings/templates
CRD_DIST=${SETTINGS_DIST}/crds
mkdir -p ${APP_DIST}
rm -rf -- "${APP_DIST}/systemserver"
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
                [ "$chart" = systemserver ] && continue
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

        # package cluster deployments to install wizard's system chart
        deploy_path="${app}/config/cluster/deploy"
        if [ -d ${deploy_path} ]; then
            ls ${deploy_path} | while read deploy; do
                run_cmd "cp -rf ${deploy_path}/${deploy} ${DEPLOY_DIST}"
            done
        fi

    done
done

# The retired tenant proxy had exclusive access through this identity.
rm -f -- "${APP_DIST}/infisical/templates/provider-mesh.yaml" "${APP_DIST}/infisical/templates/traffic-policy-enrollment.yaml"

echo "packaging launcher ..."
run_cmd "cp -rf framework/bfl/.olares/config/launcher ${DIST}/wizard/config/"
cp framework/l4-bfl-proxy/.olares/Olares.yaml "${DIST}/wizard/config/launcher/l4-proxy-release.yaml"

echo "packaging gpu ..."
run_cmd "cp -rf infrastructure/gpu/.olares/config/gpu ${DIST}/wizard/config/"

echo "packaging generic-device-plugin ..."
run_cmd "mkdir -p ${DIST}/wizard/config/generic-device-plugin"
run_cmd "cp -rf infrastructure/generic-device-plugin/.olares/generic-device-plugin.yaml ${DIST}/wizard/config/generic-device-plugin/generic-device-plugin.yaml"

echo "packaging env config ..."
run_cmd "cp -rf build/system-env.yaml ${DIST}/system-env.yaml"
run_cmd "cp -rf build/user-env.yaml ${DIST}/user-env.yaml"

cp cli/pkg/bootstrap/trafficpolicy/olares-traffic-policy-controller.yaml "${wizard_config}/network-policy-controller.yaml"
cp "${BUILD_TEMPLATE}/wizard/config/os-chart-template/values.yaml" "${wizard_config}/os-framework/values.yaml"

echo "packaging completed"
