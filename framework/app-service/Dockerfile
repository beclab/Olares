# Build the manager binary
FROM golang:1.26.0 as builder

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod github.com/beclab/Olares/framework/app-service/go.mod
COPY go.sum github.com/beclab/Olares/framework/app-service/go.sum

ENV GOPRIVATE=github.com/beclab/oac \
    GONOSUMDB=github.com/beclab/oac \
    GONOPROXY=github.com/beclab/oac

# Prefer GIT_CONFIG_* over `git config --global` so the PAT never lands in
# /root/.gitconfig (and thus never in builder image layers / cache).
RUN --mount=type=secret,id=github_token \
    TOKEN="$(cat /run/secrets/github_token)" && \
    cd github.com/beclab/Olares/framework/app-service && \
    GIT_CONFIG_COUNT=1 \
    GIT_CONFIG_KEY_0="url.https://x-access-token:${TOKEN}@github.com/.insteadof" \
    GIT_CONFIG_VALUE_0="https://github.com/" \
    go mod download

# Copy the go source
COPY cmd/ github.com/beclab/Olares/framework/app-service/cmd/
COPY controllers/ github.com/beclab/Olares/framework/app-service/controllers/
COPY pkg/ github.com/beclab/Olares/framework/app-service/pkg/

# Build
RUN cd github.com/beclab/Olares/framework/app-service && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -a -o app-service cmd/app-service/main.go && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o olares-mesh-receiver ./cmd/olares-mesh-receiver && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o wait-access ./cmd/wait-access && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o traffic-policy-controller ./cmd/traffic-policy-controller

# Keep Envoy and its runtime libraries together in the pinned release image.
FROM envoyproxy/envoy:distroless-v1.38.0
WORKDIR /
COPY --from=builder /workspace/github.com/beclab/Olares/framework/app-service/olares-mesh-receiver .
COPY --from=builder /workspace/github.com/beclab/Olares/framework/app-service/app-service .

COPY --from=builder /workspace/github.com/beclab/Olares/framework/app-service/traffic-policy-controller .

COPY --from=builder /workspace/github.com/beclab/Olares/framework/app-service/wait-access .

ENTRYPOINT ["/app-service"]
USER 65532:65532
