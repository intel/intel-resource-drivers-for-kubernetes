#
# Copyright (C) 2022-2026 Intel Corporation
#
# SPDX-License-Identifier: Apache-2.0
#

.PHONY: list-targets
list-targets:
	@echo "\nTargets:\n$$(grep -h '^[-a-zA-Z/]*:' Makefile *.mk | sort | sed -e 's/^/- /' -e 's/:.*//')\n"

ARCH=amd64
PKG = github.com/intel/intel-resource-drivers-for-kubernetes
GO111MODULE = on
GOPATH ?= $(shell go env GOPATH)
GOBIN ?= $(GOPATH)/bin
export GOPATH GOBIN GO111MODULE

GIT_COMMIT = $(shell git rev-parse HEAD 2>/dev/null|| echo unknown)
BUILD_DATE = $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
GIT_BRANCH ?= $(shell git branch --show-current 2>/dev/null || echo unknown)

TEST_IMAGE ?= gaudi-dra-driver-test-image:latest

EXT_LDFLAGS = -static
LDFLAGS = \
 -s -w \
 -X ${PKG}/pkg/version.gitCommit=${GIT_COMMIT} \
 -X ${PKG}/pkg/version.buildDate=${BUILD_DATE}


GOLICENSES_VERSION?=v1.6.0
ifneq ("$(wildcard licenses/)","")
LOCAL_LICENSES=TRUE
endif

MODULE = github.com/intel/intel-resource-drivers-for-kubernetes

REGISTRY ?= registry.local


ifndef DOCKER
	PODMAN_VERSION := $(shell command podman version 2>/dev/null)
	DOCKER_VERSION := $(shell command docker version 2>/dev/null)
    ifdef DOCKER_VERSION
        DOCKER := docker
	else ifdef PODMAN_VERSION
		DOCKER := podman
	endif
endif

DEVICE_FAKER_VERSION ?= v0.7.1
DEVICE_FAKER_IMAGE_NAME ?= intel-device-faker
DEVICE_FAKER_IMAGE_VERSION ?= $(DEVICE_FAKER_VERSION)
DEVICE_FAKER_IMAGE_TAG ?= $(REGISTRY)/$(DEVICE_FAKER_IMAGE_NAME):$(DEVICE_FAKER_IMAGE_VERSION)

COMMON_SRC = \
pkg/version/*.go

include $(CURDIR)/gpu.mk
include $(CURDIR)/gaudi.mk
include $(CURDIR)/qat.mk

.EXPORT_ALL_VARIABLES:


.PHONY: build device-faker device-faker-container-build
build: vendor gpu gaudi qat bin/intel-cdi-specs-generator bin/device-faker


bin/intel-cdi-specs-generator: cmd/cdi-specs-generator/*.go $(GPU_COMMON_SRC)
	CGO_ENABLED=1 GOOS=linux GOARCH=${ARCH} \
	  go build -a -ldflags "${LDFLAGS}" \
	  -mod vendor -o $@ ./cmd/cdi-specs-generator

bin/device-faker: cmd/device-faker/*.go
	CGO_ENABLED=0 GOOS=linux GOARCH=${ARCH} \
	  go build -a -ldflags "${LDFLAGS} -X ${PKG}/pkg/version.version=${DEVICE_FAKER_VERSION} -extldflags ${EXT_LDFLAGS}" \
	  -mod vendor -o $@ ./cmd/device-faker

device-faker: bin/device-faker
	@echo "bin/device-faker"

device-faker-container-build:
	$(DOCKER) build --pull -t $(DEVICE_FAKER_IMAGE_TAG) \
	--build-arg LOCAL_LICENSES=$(LOCAL_LICENSES) \
	--build-arg http_proxy=$(http_proxy) \
	--build-arg https_proxy=$(https_proxy) \
	--build-arg no_proxy=$(no_proxy) \
	-f Dockerfile.device-faker .

.PHONY: branch-build
# test that all commits in $GIT_BRANCH (default=current) build
branch-build:
	current=$$(git branch --show-current); echo "Current branch: $$current"; \
	for commit in $$(git log --reverse --pretty=oneline origin/master...$(GIT_BRANCH) | cut -d' ' -f1); do \
		echo "Building: '$$commit'..."; git checkout $$commit && make build; done; \
	git checkout $$current

.PHONY: containers-build
containers-build: gpu-container-build gaudi-container-build qat-container-build device-faker-container-build

.PHONY: container-local
container-local: container-build
	$(DOCKER) save -o /tmp/temp_image.tar $(GPU_IMAGE_TAG)
	sudo ctr -n k8s.io image import /tmp/temp_image.tar
	$(DOCKER) save -o /tmp/temp_image.tar $(GAUDI_IMAGE_TAG)
	sudo ctr -n k8s.io image import /tmp/temp_image.tar
	rm /tmp/temp_image.tar

.PHONY: containers-push
containers-push: containers-build gpu-container-push gaudi-container-push qat-container-push

.PHONY: clean cleanall clean-coverage
clean:
	rm -rf bin/*
cleanall: clean clean-coverage
	rm -rf vendor/* bin/* ./cmd/kubelet-gaudi-plugin/vendor/*

clean-coverage:
	rm -rf *-coverage.out coverage.html coverage.out ./cmd/kubelet-gaudi-plugin/vendor

.PHONY: rm-clientsets
rm-clientsets: rm-gpu-clientset rm-gaudi-clientset

.PHONY: generate-deepcopy
generate-deepcopy: generate-gpu-deepcopy generate-gaudi-deepcopy

.PHONY: generate-clientsets
generate-clientsets: generate-gpu-clientset generate-gaudi-clientset

.PHONY: vendor
vendor:
	go mod vendor
	cd ./cmd/kubelet-gaudi-plugin && go mod vendor

.PHONY: update-vendor
update-vendor:
	go mod tidy && go mod vendor
	cd ./cmd/kubelet-gaudi-plugin && go mod tidy && go mod vendor

.PHONY: clean-licenses
clean-licenses:
	rm -rf licenses

.PHONY: licenses
licenses: clean-licenses
	GO111MODULE=on go run github.com/google/go-licenses@$(GOLICENSES_VERSION) \
	save \
	"./cmd/kubelet-gpu-plugin" \
	"./cmd/kubelet-qat-plugin" \
	"./cmd/cdi-specs-generator" \
	"./cmd/device-faker" \
	"./cmd/qat-showdevice" \
	"./pkg/gpu/cdihelpers" \
	"./pkg/gpu/device" \
	"./pkg/gpu/discovery" \
	"./pkg/qat/cdihelpers" \
	"./pkg/qat/device" \
	"./pkg/helpers" \
	"./pkg/fakesysfs" \
	"./pkg/plugintesthelpers" \
	"./pkg/version" \
	 --save_path licenses

.PHONY: gaudi-licenses
gaudi-licenses: clean-licenses
	cd ./cmd/kubelet-gaudi-plugin && \
	GO111MODULE=on go run github.com/google/go-licenses@$(GOLICENSES_VERSION) \
	save "." --save_path $(CURDIR)/licenses

# linting targets for Go and other code
.PHONY: lint format cilint vet shellcheck yamllint noreplace lint-containerized

lint-containerized:
	$(DOCKER) run \
	-e http_proxy=$(http_proxy) \
	-e https_proxy=$(https_proxy) \
	-e no_proxy=$(no_proxy) \
	--user $(shell id -u):$(shell id -g) \
	-v "$(shell pwd)":/home/ubuntu/src:rw \
	"$(TEST_IMAGE)" \
	bash -c "cd src && make lint"

lint: vendor cilint vet klogformat noreplace shellcheck yamllint

format:
	gofmt -w -s -l ./

cilint:
	golangci-lint --max-same-issues 0 --max-issues-per-linter 0 run --timeout 4m0s ./...

vet:
	go vet $(PKG)/...

# cilint does not check klog formats. Until it does, make at least sure
# that when format parameters are given, some format function is used
# (assumes that there are no non-format percent char usage) and vice verse.
klogformat:
	@echo -e "\ntesting/klog: format calls without format args, or vice verse:"
	! git grep -n -e '\bt\..*f("[^%]*")' -e 'klog\..*f("[^%]*")' -e 'klog\..*[^f]("[^)]*%'

# "go install <pkg>@<version>" refuses any module whose go.mod has replace directives, so the
# root go.mod must stay free of them for the released commands to be installable that way. The
# gaudi plugin module is exempt: its "replace => ../../" is what lets it build against the parent
# module without a published version, and it is not installable via "go install" anyway.
noreplace:
	@echo -e "\nnoreplace: root go.mod must have no replace directives (breaks 'go install pkg@version'):"
	! grep -q -e '^replace' -e '^[[:space:]]*replace[[:space:]]' go.mod

# exclude env.sh + SC1091, shellcheck external file handling is broken
shellcheck:
	@echo -e "\nshellcheck: validate our own shell code:"
	find . -name '*.sh' | grep -v -e vendor/ -e /env.sh | xargs shellcheck -e SC1091

# Exclude Helm template files which contain Helm templating syntax
yamllint:
	@echo -e "\nyamllint: lint non-templated YAML files:"
	git ls-files '*.yaml' | xargs grep -L '^ *{{-' | xargs yamllint -d relaxed --no-warnings

.PHONE: test-image test-image-push
test-image: vendor
	@echo "Building container image with fake HLML for Gaudi tests with user $(shell id -u):$(shell id -g)"
	$(DOCKER) build \
	--build-arg UID=$(shell id -u) \
	--build-arg GID=$(shell id -g) \
	--build-arg http_proxy=$(http_proxy) \
	--build-arg https_proxy=$(https_proxy) \
	--build-arg no_proxy=$(no_proxy) \
	--platform="linux/$(ARCH)" \
	-t "$(TEST_IMAGE)" 	-f Dockerfile.gaudi-test .

test-image-push: test-image
	$(DOCKER) push "$(TEST_IMAGE)"

.PHONY: update-dependencies package-helm-charts push-helm-charts
update-dependencies:
	@helm repo add nfd https://kubernetes-sigs.github.io/node-feature-discovery/charts || true
	@helm repo update
	@set -x; for chart in charts/*; do \
		if [ -d "$$chart" ]; then \
			echo "Updating dependencies for $$chart"; \
			helm dependency update $$chart; \
			helm dependency build $$chart; \
		fi \
	done

package-helm-charts: update-dependencies
	@set -x; for chart in charts/*; do \
		if [ -d "$$chart" ]; then \
			chart_name=$$(basename $$chart); \
			chart_version=$$(awk '/^version:/ {print $$2; exit}' $$chart/Chart.yaml); \
			release_version=$$(awk '/^appVersion:/ {print $$2; exit}' $$chart/Chart.yaml); \
			echo "Packaging $$chart_name with chart version $$chart_version and application version $$release_version"; \
			helm package $$chart --version $$chart_version --app-version $$release_version --destination .charts; \
		fi \
	done

push-helm-charts: package-helm-charts
	@for tgz in .charts/*.tgz; do \
		helm push $$tgz oci://${RELEASE_REGISTRY}; \
	done

.PHONY: test html-coverage test-containerized gpu-and-qat-test gaudi-test
COVERAGE_FILE := coverage.out
# Gaudi tests expect fake HLML library to be present at /usr/lib/habanalabs/libhlml.so
# Dependency comes from gohlml package hardcoded LD_LIBRARY_PATH pointing to it.
test: gpu-and-qat-test gaudi-test

gpu-and-qat-test: vendor
ifeq ("$(container)","yes")
		@echo setting safe directory
		go test -buildvcs=false -v -coverprofile=$(COVERAGE_FILE) \
		$(shell go list ./... | grep -v -e "test/e2e" -e "pkg/fakehlml")
else
		@echo running tests
		go test -v -coverprofile=$(COVERAGE_FILE) \
		$(shell go list ./... | grep -v -e "test/e2e" -e "pkg/fakehlml")
endif

gaudi-test: vendor
ifeq ("$(container)","yes")
		@echo setting safe directory
		cd cmd/kubelet-gaudi-plugin && \
		go test -buildvcs=false -v -coverprofile=$(COVERAGE_FILE) \
		$(shell cd cmd/kubelet-gaudi-plugin && go list ./... ../../pkg/gaudi/... ../../pkg/helpers/...)
else
		@echo running tests
		cd cmd/kubelet-gaudi-plugin && \
		go test -v -coverprofile=$(COVERAGE_FILE) \
		$(shell cd cmd/kubelet-gaudi-plugin && go list ./... ../../pkg/gaudi/... ../../pkg/helpers/...)
endif

TEST_TARGET ?= test

test-containerized:
	$(DOCKER) run \
	-e container=yes \
	-e http_proxy=$(http_proxy) \
	-e https_proxy=$(https_proxy) \
	-e no_proxy=$(no_proxy) \
	--user $(shell id -u):$(shell id -g) \
	-v "$(shell pwd)":/home/ubuntu/src:rw \
	"$(TEST_IMAGE)" \
	bash -c "cd src && make $(TEST_TARGET)"

html-coverage: $(COVERAGE_FILE)
	go tool cover -html=$(COVERAGE_FILE) -o coverage.html
	@echo coverage file: coverage.html

# full test coverage (except e2e tests)
$(COVERAGE_FILE): $(shell find cmd pkg -name '*.go')
	go test -v -coverprofile=$(COVERAGE_FILE) $(shell go list ./... | grep -v "test/e2e")

# gpu coverage
gpu-coverage.out: $(shell find cmd/kubelet-gpu-plugin pkg/gpu pkg/helpers -name '*.go')
	go test -v -coverprofile=$@ $(shell go list ./cmd/kubelet-gpu-plugin/... ./pkg/gpu/... ./pkg/helpers/...)

# qat coverage
qat-coverage.out: $(shell find cmd/kubelet-qat-plugin cmd/qat-showdevice pkg/qat pkg/helpers -name '*.go')
	go test -v -coverprofile=$@ $(shell go list ./cmd/kubelet-qat-plugin/... ./cmd/qat-showdevice/... ./pkg/qat/... ./pkg/helpers/...)

# gaudi coverage
gaudi-coverage.out: $(shell find cmd/kubelet-gaudi-plugin pkg/gaudi pkg/helpers -path ./cmd/kubelet-gaudi-plugin/vendor -prune -name '*.go')
	cd cmd/kubelet-gaudi-plugin && CGO_ENABLED=1 go test -v -coverprofile=$(CURDIR)/$@ \
		$(shell cd cmd/kubelet-gaudi-plugin && go list ./... ../../pkg/gaudi/... ../../pkg/helpers/...)

# cdi-specs-generator coverage
cdispecsgen-coverage.out: $(shell find cmd/cdi-specs-generator pkg/gpu pkg/gaudi pkg/helpers -name '*.go')
	go test -v -coverprofile=$@ $(shell go list ./cmd/cdi-specs-generator/... ./pkg/gpu/... ./pkg/gaudi/... ./pkg/helpers/...)

.PHONY: gaudi-coverage
gaudi-coverage: clean-coverage vendor copytests gaudi-coverage.out
	cd cmd/kubelet-gaudi-plugin && CGO_ENABLED=1 go tool cover -func=$(CURDIR)/$@.out

.PHONY: %-coverage
%-coverage: %-coverage.out
	go tool cover -func=$@.out

.PHONY: coverage-check
coverage-check: coverage.out
	.github/scripts/coverage_check.sh gpu-coverage 70
	.github/scripts/coverage_check.sh gaudi-coverage 70
	.github/scripts/coverage_check.sh qat-coverage 70


.PHONY: copytests
copytests:
	@echo "Copying test files to cmd/kubelet-gaudi-plugin/vendor to make them available for gaudi coverage testing which executes tests in that directory and its subdirectories only."
	@find . -name '*_test.go' | grep -v cmd/kubelet-gaudi-plugin | xargs -I{} cp --parents {} cmd/kubelet-gaudi-plugin/vendor/github.com/intel/intel-resource-drivers-for-kubernetes
