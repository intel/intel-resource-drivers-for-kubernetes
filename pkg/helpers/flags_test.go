//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package helpers_test

import (
	"os"
	"path"
	"strings"
	"testing"

	"github.com/intel/intel-resource-drivers-for-kubernetes/pkg/helpers"
	testhelpers "github.com/intel/intel-resource-drivers-for-kubernetes/pkg/plugintesthelpers"
)

const fakeKubeConfig = `apiVersion: v1
kind: Config
clusters:
- name: fake
  cluster:
    server: https://127.0.0.1:6443
contexts:
- name: fake
  context:
    cluster: fake
    user: fake
current-context: fake
users:
- name: fake
  user:
    token: fake-token
`

func TestNewClientSets(t *testing.T) {
	// Ensure in-cluster configuration is not available.
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	testDirs, err := testhelpers.NewTestDirs("test-driver")
	defer testhelpers.CleanupTest(t, "TestNewClientSets", testDirs.TestRoot)
	if err != nil {
		t.Fatalf("setup error: %v", err)
	}

	kubeConfigPath := path.Join(testDirs.TestRoot, "kubeconfig")
	if err := os.WriteFile(kubeConfigPath, []byte(fakeKubeConfig), 0600); err != nil {
		t.Fatalf("setup error: could not write kubeconfig: %v", err)
	}

	tests := []struct {
		name        string
		config      helpers.KubeClientConfig
		expectedErr string
	}{
		{
			name:   "valid kubeconfig",
			config: helpers.KubeClientConfig{KubeConfig: kubeConfigPath, KubeAPIQPS: 7, KubeAPIBurst: 11},
		},
		{
			name:        "missing kubeconfig",
			config:      helpers.KubeClientConfig{KubeConfig: path.Join(testDirs.TestRoot, "missing")},
			expectedErr: "create out-of-cluster client configuration",
		},
		{
			name:        "not in cluster",
			config:      helpers.KubeClientConfig{},
			expectedErr: "create in-cluster client configuration",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			csconfig, err := tt.config.NewClientSetConfig()
			if tt.expectedErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.expectedErr) {
					t.Fatalf("expected error containing %q, got: %v", tt.expectedErr, err)
				}
				if _, err := tt.config.NewClientSets(); err == nil {
					t.Error("expected NewClientSets to fail")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if csconfig.QPS != float32(tt.config.KubeAPIQPS) || csconfig.Burst != tt.config.KubeAPIBurst {
				t.Errorf("expected QPS %v and Burst %v, got %v and %v", tt.config.KubeAPIQPS, tt.config.KubeAPIBurst, csconfig.QPS, csconfig.Burst)
			}

			clientSets, err := tt.config.NewClientSets()
			if err != nil {
				t.Fatalf("unexpected error creating client sets: %v", err)
			}
			if clientSets.Core == nil {
				t.Error("expected core client to be created")
			}
		})
	}
}
