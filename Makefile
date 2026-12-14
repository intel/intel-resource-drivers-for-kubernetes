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

GIT_COMMIT = $(shell git rev-parse HEAD)
BUILD_DATE = $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
GIT_BRANCH ?= $(shell git branch --show-current)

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

COMMON_SRC = \
pkg/version/*.go

include $(CURDIR)/qat.mk

.EXPORT_ALL_VARIABLES:


.PHONY: build
build: qat

.PHONY: branch-build
# test that all commits in $GIT_BRANCH (default=current) build
branch-build:
	current=$$(git branch --show-current); echo "Current branch: $$current"; \
	for commit in $$(git log --reverse --pretty=oneline origin/master...$(GIT_BRANCH) | cut -d' ' -f1); do \
		echo "Building: '$$commit'..."; git checkout $$commit && make build; done; \
	git checkout $$current

.PHONY: containers-build
containers-build: qat-container-build

.PHONY: containers-push
containers-push: containers-build qat-container-push

.PHONY: clean cleanall clean-coverage
clean:
	rm -rf bin/*
cleanall: clean clean-coverage
	rm -rf bin/*

clean-coverage:
	rm -rf *-coverage.out coverage.html coverage.out

.PHONY: clean-licenses
clean-licenses:
	rm -rf licenses

.PHONY: licenses
licenses: clean-licenses
	GO111MODULE=on go run github.com/google/go-licenses@$(GOLICENSES_VERSION) \
	save \
	"./cmd/kubelet-qat-plugin" \
	"./cmd/qat-showdevice" \
	"./pkg/qat/cdihelpers" \
	"./pkg/qat/device" \
	"./pkg/helpers" \
	"./pkg/fakesysfs" \
	"./pkg/plugintesthelpers" \
	"./pkg/version" \
	 --save_path licenses

# linting targets for Go and other code
.PHONY: lint check format cilint vet shellcheck yamllint noreplace

lint: cilint check

# all checks except golangci-lint
check: vet klogformat noreplace shellcheck yamllint

format:
	gofmt -w -s -l ./

cilint:
	golangci-lint run ./...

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
noreplace:
	@echo -e "\nnoreplace: root go.mod must have no replace directives (breaks 'go install pkg@version'):"
	! grep -q -e '^replace' -e '^[[:space:]]*replace[[:space:]]' go.mod

# exclude env.sh + SC1091, shellcheck external file handling is broken
shellcheck:
	@echo -e "\nshellcheck: validate our own shell code:"
	find . -name '*.sh' | grep -v -e /env.sh | xargs shellcheck -e SC1091

# Exclude Helm template files which contain Helm templating syntax
yamllint:
	@echo -e "\nyamllint: lint non-templated YAML files:"
	git ls-files '*.yaml' | xargs grep -L '^ *{{-' | xargs yamllint -d relaxed --no-warnings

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

.PHONY: test html-coverage
COVERAGE_FILE := coverage.out

test:
	go test -v -coverprofile=$(COVERAGE_FILE) \
		$(shell go list ./... | grep -v -e "test/e2e")

html-coverage: $(COVERAGE_FILE)
	go tool cover -html=$(COVERAGE_FILE) -o coverage.html
	@echo coverage file: coverage.html

# full test coverage (except e2e tests)
$(COVERAGE_FILE): $(shell find cmd pkg -name '*.go')
	go test -v -coverprofile=$(COVERAGE_FILE) $(shell go list ./... | grep -v "test/e2e")

# qat coverage
qat-coverage.out: $(shell find cmd/kubelet-qat-plugin cmd/qat-showdevice pkg/qat pkg/helpers -name '*.go')
	go test -v -coverprofile=$@ $(shell go list ./cmd/kubelet-qat-plugin/... ./cmd/qat-showdevice/... ./pkg/qat/... ./pkg/helpers/...)

.PHONY: %-coverage
%-coverage: %-coverage.out
	go tool cover -func=$@.out

.PHONY: coverage-check
coverage-check: coverage.out
	.github/scripts/coverage_check.sh qat-coverage 70
