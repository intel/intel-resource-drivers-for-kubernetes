//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"context"
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/tools/cache"
	"k8s.io/utils/ptr"
)

func newTestPod(name string, claims ...corev1.PodResourceClaim) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "ns1", Name: name, UID: types.UID(name + "-uid")},
		Spec:       corev1.PodSpec{NodeName: "node1", ResourceClaims: claims},
	}
}

func TestPodObjClaims(t *testing.T) {
	claim := corev1.PodResourceClaim{Name: "gpu", ResourceClaimName: ptr.To("claim1")}
	// Claim from a template, generated claim name is in the Pod status.
	templateClaim := corev1.PodResourceClaim{Name: "template", ResourceClaimTemplateName: ptr.To("template1")}

	pod := newTestPod("pod1", claim, templateClaim, claim)
	if claims := podObjClaims(pod); !reflect.DeepEqual(claims, []string{"ns1/claim1"}) {
		t.Errorf("unexpected claims before the template claim is generated: %v", claims)
	}

	pod.Status.ResourceClaimStatuses = []corev1.PodResourceClaimStatus{{Name: "template", ResourceClaimName: ptr.To("pod1-template-abcde")}}
	if claims := podObjClaims(pod); !reflect.DeepEqual(claims, []string{"ns1/claim1", "ns1/pod1-template-abcde"}) {
		t.Errorf("unexpected claims before the extended resource claim is generated: %v", claims)
	}

	// Claim generated for the extended resource requests.
	pod.Status.ExtendedResourceClaimStatus = &corev1.PodExtendedResourceClaimStatus{
		ResourceClaimName: "pod1-extended-resources-fghij",
		RequestMappings:   []corev1.ContainerExtendedResourceRequest{{ContainerName: "ctr", ResourceName: "gpu.intel.com/xe", RequestName: "container-0-request-0"}},
	}
	expected := []string{"ns1/claim1", "ns1/pod1-extended-resources-fghij", "ns1/pod1-template-abcde"}
	if claims := podObjClaims(pod); !reflect.DeepEqual(claims, expected) {
		t.Errorf("unexpected claims: %v, expected %v", claims, expected)
	}
	if claims := podObjClaims(cache.DeletedFinalStateUnknown{Key: "ns1/pod1", Obj: pod}); !reflect.DeepEqual(claims, expected) {
		t.Errorf("unexpected claims of deleted Pod: %v, expected %v", claims, expected)
	}

	stripped, err := stripPod(pod)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if claims := podObjClaims(stripped); !reflect.DeepEqual(claims, expected) {
		t.Errorf("unexpected claims of stripped Pod: %v, expected %v", claims, expected)
	}

	for _, phase := range []corev1.PodPhase{corev1.PodSucceeded, corev1.PodFailed} {
		pod.Status.Phase = phase
		if claims := podObjClaims(pod); len(claims) != 0 {
			t.Errorf("unexpected claims of %v Pod: %v", phase, claims)
		}
	}
}

func TestPodWatcher(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	claim1 := corev1.PodResourceClaim{Name: "gpu", ResourceClaimName: ptr.To("claim1")}
	client := kubefake.NewClientset(newTestPod("pod1", claim1), newTestPod("other"))

	changes := make(chan []types.NamespacedName, 10)
	watcher := newPodWatcher(client, "node1", func(_ context.Context, claims []types.NamespacedName) {
		changes <- claims
	})
	if err := watcher.start(ctx); err != nil {
		t.Fatalf("failed to start: %v", err)
	}
	defer watcher.stop()

	expectChange := func(expected []types.NamespacedName) {
		t.Helper()
		select {
		case claims := <-changes:
			if !reflect.DeepEqual(claims, expected) {
				t.Errorf("unexpected changed claims: %v, expected %v", claims, expected)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for Pod change")
		}
	}
	expectNoChange := func() {
		t.Helper()
		select {
		case claims := <-changes:
			t.Errorf("unexpected Pod change: %v", claims)
		case <-time.After(200 * time.Millisecond):
		}
	}
	expectPods := func(expected []claimPod) {
		t.Helper()
		if pods := watcher.claimPods("ns1", "claim1"); !reflect.DeepEqual(pods, expected) {
			t.Errorf("unexpected Pods of claim1: %+v, expected %+v", pods, expected)
		}
	}

	// Initial Pods are reported once, after the sync.
	expectChange(nil)
	expectNoChange()
	pod1 := claimPod{Namespace: "ns1", Name: "pod1", UID: "pod1-uid"}
	expectPods([]claimPod{pod1})

	pod2 := newTestPod("pod2", claim1)
	if _, err := client.CoreV1().Pods("ns1").Create(ctx, pod2, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to create Pod: %v", err)
	}
	claim1Name := []types.NamespacedName{{Namespace: "ns1", Name: "claim1"}}
	expectChange(claim1Name)
	expectPods([]claimPod{pod1, {Namespace: "ns1", Name: "pod2", UID: "pod2-uid"}})

	// Updates that do not change the claims are ignored.
	pod2.Status.Phase = corev1.PodRunning
	if _, err := client.CoreV1().Pods("ns1").UpdateStatus(ctx, pod2, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("failed to update Pod: %v", err)
	}
	expectNoChange()

	// Finished Pod does not use the claim anymore.
	pod2.Status.Phase = corev1.PodSucceeded
	if _, err := client.CoreV1().Pods("ns1").UpdateStatus(ctx, pod2, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("failed to update Pod: %v", err)
	}
	expectChange(claim1Name)
	expectPods([]claimPod{pod1})

	if err := client.CoreV1().Pods("ns1").Delete(ctx, "pod1", metav1.DeleteOptions{}); err != nil {
		t.Fatalf("failed to delete Pod: %v", err)
	}
	expectChange(claim1Name)
	expectPods([]claimPod{})

	// Pod that requests an extended resource backed by DRA, with the claim
	// generated after the Pod is created.
	pod3 := newTestPod("pod3")
	if _, err := client.CoreV1().Pods("ns1").Create(ctx, pod3, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to create Pod: %v", err)
	}
	expectNoChange()
	pod3.Status.ExtendedResourceClaimStatus = &corev1.PodExtendedResourceClaimStatus{ResourceClaimName: "claim1"}
	if _, err := client.CoreV1().Pods("ns1").UpdateStatus(ctx, pod3, metav1.UpdateOptions{}); err != nil {
		t.Fatalf("failed to update Pod: %v", err)
	}
	expectChange(claim1Name)
	expectPods([]claimPod{{Namespace: "ns1", Name: "pod3", UID: "pod3-uid"}})

	// Pod without claims is ignored.
	if err := client.CoreV1().Pods("ns1").Delete(ctx, "other", metav1.DeleteOptions{}); err != nil {
		t.Fatalf("failed to delete Pod: %v", err)
	}
	expectNoChange()
}

func TestPodWatcherNil(t *testing.T) {
	var watcher *podWatcher
	if err := watcher.start(context.Background()); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if pods := watcher.claimPods("ns1", "claim1"); pods != nil {
		t.Errorf("unexpected Pods: %v", pods)
	}
	watcher.stop()
}
