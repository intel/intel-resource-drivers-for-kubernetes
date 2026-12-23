//
// Copyright (C) 2025-2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package gpu

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/kubernetes/test/e2e/framework"
	e2ekubectl "k8s.io/kubernetes/test/e2e/framework/kubectl"
	e2epod "k8s.io/kubernetes/test/e2e/framework/pod"
	admissionapi "k8s.io/pod-security-admission/api"

	"github.com/intel/intel-resource-drivers-for-kubernetes/test/e2e/utils"
)

const (
	gpuNamespace                  = "intel-gpu-resource-driver"
	gpuDeviceClassYaml            = "deployments/gpu/base/device-class.yaml"
	gpuNamespaceYaml              = "deployments/gpu/base/namespace.yaml"
	gpuDriverYaml                 = "deployments/gpu/base/resource-driver.yaml"
	gpuDeviceFakerKustomization   = "deployments/gpu/overlays/device-faker/kustomization.yaml"
	gpuResourceClaimTemplateYaml  = "deployments/gpu/examples/resource-claim-template.yaml"
	gpuSampleAppKustomizationYaml = "deployments/gpu/tests/gpu-sample-app/kustomization.yaml"
	gpuImageEnvVar                = "GPU_IMAGE_TAG"
)

var gpuDriverImageRegexp = regexp.MustCompile(`(?m)^(\s*image:\s*)\S*intel-gpu-resource-driver\S*$`)

var (
	gpuDeviceClassYamlPath           string
	gpuNamespaceYamlPath             string
	gpuDriverYamlPath                string
	gpuDeviceFakerKustomizationPath  string
	gpuResourceClaimTemplateYamlPath string
)

func init() {
	ginkgo.Describe("GPU DRA Driver", describeGpuDraDriver)
}

func describeGpuDraDriver() {
	f := framework.NewDefaultFramework("gpudra")
	f.NamespacePodSecurityEnforceLevel = admissionapi.LevelPrivileged

	filePaths := map[string]*string{
		gpuDeviceClassYaml:           &gpuDeviceClassYamlPath,
		gpuNamespaceYaml:             &gpuNamespaceYamlPath,
		gpuDriverYaml:                &gpuDriverYamlPath,
		gpuDeviceFakerKustomization:  &gpuDeviceFakerKustomizationPath,
		gpuResourceClaimTemplateYaml: &gpuResourceClaimTemplateYamlPath,
	}
	for file, pathVar := range filePaths {
		locatedPath, err := utils.LocateRepoFile(file)
		if err != nil {
			framework.Failf("unable to locate %q: %v", file, err)
		}
		*pathVar = locatedPath
	}

	ginkgo.BeforeEach(func(ctx context.Context) {
		ginkgo.By("deploying GPU plugin")
		e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", gpuNamespaceYamlPath)

		if os.Getenv("GPU_E2E_USE_DEVICE_FAKER") == "true" {
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-k", filepath.Dir(gpuDeviceFakerKustomizationPath))
		} else {
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", gpuDriverYamlPath)
		}

		e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", driverYamlWithImage(gpuDriverYamlPath))
		_, err := e2epod.WaitForPodsWithLabelRunningReady(ctx, f.ClientSet, gpuNamespace,
			labels.Set{"app": "intel-gpu-resource-driver-kubelet-plugin"}.AsSelector(), 1 /* one replica */, 100*time.Second)
		if err != nil {
			framework.Failf("failed to wait for GPU driver pod: %v", err)
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "get", "pods")
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "describe", "daemonset", "intel-gpu-resource-driver-kubelet-plugin")
		}
		e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", gpuDeviceClassYamlPath)
		e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", gpuResourceClaimTemplateYamlPath)
		time.Sleep(10 * time.Second)
	})

	ginkgo.AfterEach(func(ctx context.Context) {
		ginkgo.By("undeploying all in the GPU namespace")
		e2ekubectl.RunKubectlOrDie(gpuNamespace, "delete", "-f", gpuNamespaceYamlPath)
	})

	ginkgo.Context("When GPU DRA driver is running in bare metal", func() {
		ginkgo.It("deploys a GPU sample application pod", func(ctx context.Context) {
			gpuSampleAppKustomizeDir, err := utils.LocateRepoFile(gpuSampleAppKustomizationYaml)
			if err != nil {
				framework.Failf("unable to locate %q: %v", gpuSampleAppKustomizationYaml, err)
			}
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-k", filepath.Dir(gpuSampleAppKustomizeDir))

			ginkgo.By("waiting the GPU sample app pod to finish successfully")
			err = e2epod.WaitForPodSuccessInNamespaceTimeout(ctx, f.ClientSet, "gpu-sample-app", gpuNamespace, 300*time.Second)
			gomega.Expect(err).To(gomega.BeNil(), utils.GetPodLogs(ctx, f, "gpu-sample-app", "gpu-sample-app"))
		})

		testCases := []struct {
			testName      string
			yamlFile      string
			deployMsg     string
			podName       string
			containerName string
			skipWithFaker bool
		}{
			{
				testName:      "requests multiple GPUs",
				yamlFile:      "deployments/gpu/tests/multi-gpu/multi-gpu-pod.yaml",
				deployMsg:     "deploying pod requesting multiple GPUs",
				podName:       "multi-gpu-test",
				containerName: "with-resource",
			},
			{
				testName:      "selects GPU by family",
				yamlFile:      "deployments/gpu/tests/family-selector/family-selector-pod.yaml",
				deployMsg:     "deploying pod with GPU family selector",
				podName:       "family-selector-test",
				containerName: "with-resource",
			},
			{
				testName:      "selects GPU by memory capacity",
				yamlFile:      "deployments/gpu/tests/memory-selector/memory-selector-pod.yaml",
				deployMsg:     "deploying pod with GPU memory capacity selector",
				podName:       "memory-selector-test",
				containerName: "with-resource",
				skipWithFaker: true,
			},
			{
				testName:      "selects GPU by driver type",
				yamlFile:      "deployments/gpu/tests/driver-selector/driver-selector-pod.yaml",
				deployMsg:     "deploying pod with GPU driver type selector",
				podName:       "driver-selector-test",
				containerName: "with-resource",
			},
			{
				testName:      "verifies SR-IOV attribute on capable GPUs",
				yamlFile:      "deployments/gpu/tests/sriov-check/sriov-check-pod.yaml",
				deployMsg:     "deploying pod to check SR-IOV attribute",
				podName:       "sriov-check-test",
				containerName: "with-resource",
			},
			{
				testName:      "shares GPU between multiple containers",
				yamlFile:      "deployments/gpu/tests/multi-container/multi-container-pod.yaml",
				deployMsg:     "deploying pod with multiple containers sharing GPU",
				podName:       "multi-container-test",
				containerName: "first-container",
			},
			{
				// The first subrequest of the prioritized list cannot be
				// satisfied, so the allocation result refers to the second one
				// with the "<request>/<subrequest>" request name.
				testName:      "selects GPU with firstAvailable request",
				yamlFile:      "deployments/gpu/tests/first-available/first-available-pod.yaml",
				deployMsg:     "deploying pod with prioritized list (firstAvailable) GPU request",
				podName:       "first-available-test",
				containerName: "with-resource",
			},
		}

		for _, tc := range testCases {
			tc := tc
			ginkgo.It(tc.testName, func(ctx context.Context) {
				if os.Getenv("GPU_E2E_USE_DEVICE_FAKER") == "true" && tc.skipWithFaker {
					ginkgo.Skip("skipping HW-specific selector test when device-faker is enabled")
				}

				testFile, err := utils.LocateRepoFile(tc.yamlFile)
				if err != nil {
					framework.Failf("unable to locate test file %q: %v", tc.yamlFile, err)
				}

				ginkgo.By(tc.deployMsg)
				e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", testFile)

				ginkgo.By("waiting for " + tc.podName + " pod to finish successfully")
				err = e2epod.WaitForPodSuccessInNamespaceTimeout(ctx, f.ClientSet, tc.podName, gpuNamespace, 300*time.Second)
				gomega.Expect(err).To(gomega.BeNil(), utils.GetPodLogs(ctx, f, tc.podName, tc.containerName))
			})
		}
	})

	ginkgo.Context("When GPU DRA driver is running in CRI simics", func() {
		ginkgo.It("deploys a GPU sample application pod", func(ctx context.Context) {
			gpuSampleAppKustomizeDir, err := utils.LocateRepoFile(gpuSampleAppKustomizationYaml)
			if err != nil {
				framework.Failf("unable to locate %q: %v", gpuSampleAppKustomizationYaml, err)
			}
			e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-k", filepath.Dir(gpuSampleAppKustomizeDir))

			ginkgo.By("waiting the GPU sample app pod to finish successfully")
			err = e2epod.WaitForPodSuccessInNamespaceTimeout(ctx, f.ClientSet, "gpu-sample-app", gpuNamespace, 300*time.Second)
			gomega.Expect(err).To(gomega.BeNil(), utils.GetPodLogs(ctx, f, "gpu-sample-app", "gpu-sample-app"))
		})

		testCases := []struct {
			testName      string
			yamlFile      string
			deployMsg     string
			podName       string
			containerName string
		}{
			{
				testName:      "shares GPU between multiple containers",
				yamlFile:      "deployments/gpu/tests/multi-container/multi-container-pod.yaml",
				deployMsg:     "deploying pod with multiple containers sharing GPU",
				podName:       "multi-container-test",
				containerName: "first-container",
			},
		}

		for _, tc := range testCases {
			tc := tc
			ginkgo.It(tc.testName, func(ctx context.Context) {
				testFile, err := utils.LocateRepoFile(tc.yamlFile)
				if err != nil {
					framework.Failf("unable to locate test file %q: %v", tc.yamlFile, err)
				}

				ginkgo.By(tc.deployMsg)
				e2ekubectl.RunKubectlOrDie(gpuNamespace, "apply", "-f", testFile)

				ginkgo.By("waiting for " + tc.podName + " pod to finish successfully")
				err = e2epod.WaitForPodSuccessInNamespaceTimeout(ctx, f.ClientSet, tc.podName, gpuNamespace, 300*time.Second)
				gomega.Expect(err).To(gomega.BeNil(), utils.GetPodLogs(ctx, f, tc.podName, tc.containerName))
			})
		}
	})
}

// driverYamlWithImage returns the path of the driver YAML to deploy. If GPU_IMAGE_TAG
// is set, a temporary copy of the YAML with the driver image replaced is returned.
func driverYamlWithImage(yamlPath string) string {
	image := os.Getenv(gpuImageEnvVar)
	if image == "" {
		return yamlPath
	}

	content, err := os.ReadFile(yamlPath)
	if err != nil {
		framework.Failf("unable to read %q: %v", yamlPath, err)
	}

	if !gpuDriverImageRegexp.Match(content) {
		framework.Failf("no GPU driver image found in %q", yamlPath)
	}
	content = gpuDriverImageRegexp.ReplaceAllFunc(content, func(line []byte) []byte {
		prefix := gpuDriverImageRegexp.FindSubmatch(line)[1]
		return append(append([]byte{}, prefix...), image...)
	})

	patchedPath := filepath.Join(ginkgo.GinkgoT().TempDir(), filepath.Base(yamlPath))
	if err := os.WriteFile(patchedPath, content, 0o600); err != nil {
		framework.Failf("unable to write %q: %v", patchedPath, err)
	}

	ginkgo.By("using GPU driver image " + image)
	return patchedPath
}
