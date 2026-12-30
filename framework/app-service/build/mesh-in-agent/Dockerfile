# syntax=docker/dockerfile:1.7
# Shared HTTP caller. The multi-arch base includes the nginx.org APK signing key.
ARG NGINX_IMAGE=nginx:1.30.9-alpine-slim@sha256:2192246648c6f5e77d39051cc572201eca0eb006a4bad0347eeab4768415b682
FROM ${NGINX_IMAGE}

ARG NGINX_IMAGE
ARG NJS_VERSION=1.0.3
ARG MESH_IN_UID=1651
ARG SOURCE_COMMIT=unknown
ARG BUILD_DATE=unknown

# NGINX_VERSION is provided by the pinned base. Install the matching njs ABI
# without pulling the full Alpine variant's GeoIP, XSLT, image and ACME modules.
RUN set -eu; \
    njs="nginx-module-njs=${NGINX_VERSION}.${NJS_VERSION}-r1"; \
    apk add --no-cache -X https://nginx.org/packages/alpine/v3.24/main "$njs" iptables; \
    test "$(nginx -v 2>&1)" = "nginx version: nginx/${NGINX_VERSION}"; \
    test -f /usr/lib/nginx/modules/ngx_http_js_module.so; \
    command -v iptables; \
    command -v nslookup; \
    addgroup -g "${MESH_IN_UID}" -S meshin; \
    adduser -u "${MESH_IN_UID}" -S -G meshin -H -D -h /var/cache/nginx -s /sbin/nologin meshin; \
    mkdir -p /tmp/mesh-in /var/log/nginx /var/cache/nginx; \
    chown meshin:meshin /tmp/mesh-in /var/log/nginx /var/cache/nginx; \
    sed -i 's/^[[:space:]]*user[[:space:]].*/user meshin;/' /etc/nginx/nginx.conf; \
    mkdir -p /usr/share/doc/mesh-in-agent; \
    { \
      echo "base_image=${NGINX_IMAGE}"; \
      echo "nginx_version=${NGINX_VERSION}"; \
      echo "mesh_in_uid=${MESH_IN_UID}"; \
      echo "nginx_module_njs_apk=${njs}"; \
      echo "njs_version=${NJS_VERSION}"; \
      echo "extra_apk=iptables"; \
    } > /usr/share/doc/mesh-in-agent/UPSTREAM_SOURCES.txt

LABEL org.opencontainers.image.title="beclab/mesh-in-agent" \
      org.opencontainers.image.description="Olares HTTP caller (nginx ${NGINX_VERSION} alpine-slim + njs)" \
      org.opencontainers.image.vendor="beclab / Olares" \
      org.opencontainers.image.source="https://github.com/beclab/Olares" \
      org.opencontainers.image.version="${NGINX_VERSION}-r1" \
      org.opencontainers.image.revision="${SOURCE_COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}" \
      org.opencontainers.image.licenses="BSD-2-Clause" \
      io.olares.image.role="mesh-in-agent" \
      io.olares.image.engine="nginx-njs" \
      io.olares.image.uid="${MESH_IN_UID}"
