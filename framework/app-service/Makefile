
# Image URL to use all building/pushing image targets
IMG ?= controller:latest
# ENVTEST_K8S_VERSION refers to the version of kubebuilder assets to be downloaded by envtest binary.
ENVTEST_K8S_VERSION = 1.24.2

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

##@ General

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk commands is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
	$(CONTROLLER_GEN) crd paths="./..." output:crd:artifacts:config=.olares/config/cluster/crds

.PHONY: generate
generate: controller-gen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations.
	$(CONTROLLER_GEN) object:headerFile="hack/boilerplate.go.txt" paths="./..."

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: test
test: manifests generate fmt vet envtest ## Run tests.
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VERSION) -p path)" go test ./... -coverprofile cover.out

# Packages with reliable, cluster-independent tests. Other packages
# (pkg/kubesphere, pkg/task) require a live cluster and pkg/utils carries a
# pre-existing environment-dependent test, so they are excluded from CI.
TEST_UNIT_PKGS ?= ./controllers/... ./pkg/access/... ./pkg/apiserver/... ./pkg/admission/... ./pkg/systemenv/... ./pkg/webhook/... ./pkg/attachments/... ./pkg/appcfg/... ./pkg/appinstaller/... ./pkg/compute/... ./pkg/security/... ./pkg/tapr/... ./pkg/users/userspace/v1/... ./pkg/utils/app/... ./pkg/gateway/callerjwt/...

.PHONY: test-network-policy
test-network-policy: envtest
	cd networkpolicy && go test -race ./...
	@assets="$$($(ENVTEST) use 1.33.0 -p path)" && test -n "$$assets" && \
		OLARES_NP_ENVTEST_ASSETS="$$assets" go test -race ./cmd/olares-traffic-policy-controller && \
		cd ../../cli && OLARES_NP_ENVTEST_ASSETS="$$assets" go test -race ./pkg/bootstrap/trafficpolicy -run '^TestBootstrapManifestRetryOnAPIServer$$'

.PHONY: test-unit
test-unit: envtest handler-contract-check test-network-policy ## Run the curated unit + integration suite with the race detector (skips manifests/generate/fmt/vet regeneration).
	KUBEBUILDER_ASSETS="$(shell $(ENVTEST) use $(ENVTEST_K8S_VERSION) -p path)" go test -race $(TEST_UNIT_PKGS) ./pkg/applifecycle/... -coverprofile cover.out

##@ Handler contract enforcement (see pkg/applifecycle/CONTRACT.md)

# Rules 1-3 are enforced two ways:
#   1. `go test ./pkg/applifecycle/handlers/...` triggers
#      pkg/applifecycle/handlers/purity_test.go, which calls
#      handlerpurity.CheckDir(".") — no extra tooling required.
#   2. The standalone binary built below runs the same analyzer
#      through go/analysis's singlechecker, so CI can gate on it
#      without spinning up the full `go test` matrix.
# Rule 4 is enforced at runtime by domain.Engine.Step
# (ErrUndeclaredTransition). Rule 5 by code review + the compile-time
# closedness of the Action sum type.
HANDLERPURITY_BIN ?= $(LOCALBIN)/handlerpurity

.PHONY: handlerpurity-bin
handlerpurity-bin: $(HANDLERPURITY_BIN) ## Build the handlerpurity standalone analyzer binary.
$(HANDLERPURITY_BIN): $(LOCALBIN)
	go build -o $(HANDLERPURITY_BIN) ./cmd/handlerpurity

.PHONY: handler-contract-check
handler-contract-check: handlerpurity-bin ## Enforce CONTRACT.md rules 1-3 on pkg/applifecycle/handlers/... (no golangci-lint required).
	$(HANDLERPURITY_BIN) ./pkg/applifecycle/handlers/...

.PHONY: lint
lint: handler-contract-check ## Full lint pass. Delegates to golangci-lint when it is installed, and always runs handler-contract-check.
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./pkg/applifecycle/... ; \
	else \
		echo "golangci-lint not installed; skipping .golangci.yml pass (handler-contract-check already enforced by the go/analysis binary)"; \
	fi

##@ Build app-service

.PHONY: build
build: generate fmt vet ## Build app-service and app-admission binaries.
	go build -o bin/app-service ./cmd/app-service
	go build -o bin/olares-traffic-policy-controller ./cmd/olares-traffic-policy-controller
	go build -o bin/app-admission ./cmd/app-admission

.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	go run ./cmd/app-service/main.go

.PHONY: docker-build
docker-build: test ## Build docker image with the manager.
	docker build -t ${IMG} .

.PHONY: docker-push
docker-push: ## Push docker image with the manager.
	docker push ${IMG}


##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: install
install: manifests kustomize ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	$(KUSTOMIZE) build config/crd | kubectl apply -f -

.PHONY: uninstall
uninstall: manifests kustomize ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/crd | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: deploy
deploy: manifests kustomize ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	cd config/manager && $(KUSTOMIZE) edit set image controller=${IMG}
	$(KUSTOMIZE) build config/default | kubectl apply -f -

.PHONY: undeploy
undeploy: ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	$(KUSTOMIZE) build config/default | kubectl delete --ignore-not-found=$(ignore-not-found) -f -

.PHONY: update-codegen
update-codegen: ## generator clientset code.
	./hack/update-codegen.sh


##@ Build Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p $(LOCALBIN)

## Tool Binaries
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest

## Tool Versions
KUSTOMIZE_VERSION ?= v3.8.7
CONTROLLER_TOOLS_VERSION ?= v0.19.0
# Pin setup-envtest to the controller-runtime release matching go.mod; @latest
# now requires a newer Go toolchain than this module builds with.
ENVTEST_VERSION ?= release-0.22

KUSTOMIZE_INSTALL_SCRIPT ?= "https://raw.githubusercontent.com/kubernetes-sigs/kustomize/master/hack/install_kustomize.sh"
.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	test -s $(LOCALBIN)/kustomize || { curl -s $(KUSTOMIZE_INSTALL_SCRIPT) | bash -s -- $(subst v,,$(KUSTOMIZE_VERSION)) $(LOCALBIN); }

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	test -s $(LOCALBIN)/controller-gen || GOBIN=$(LOCALBIN) go install sigs.k8s.io/controller-tools/cmd/controller-gen@$(CONTROLLER_TOOLS_VERSION)

.PHONY: envtest
envtest: $(ENVTEST) ## Download envtest-setup locally if necessary.
$(ENVTEST): $(LOCALBIN)
	test -s $(LOCALBIN)/setup-envtest || GOBIN=$(LOCALBIN) go install sigs.k8s.io/controller-runtime/tools/setup-envtest@$(ENVTEST_VERSION)

.PHONY: build-admission
build-admission: ## Build the standalone admission binary.
	go build -o bin/app-admission ./cmd/app-admission
