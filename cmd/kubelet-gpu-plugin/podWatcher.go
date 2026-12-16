//
// Copyright (C) 2026 Intel Corporation
//
// SPDX-License-Identifier: Apache-2.0
//

package main

import (
	"cmp"
	"context"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	coreinformers "k8s.io/client-go/informers/core/v1"
	coreclientset "k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/dynamic-resource-allocation/resourceclaim"
	"k8s.io/klog/v2"
)

// podClaimIndex indexes the Pods by the "namespace/name" keys of the
// ResourceClaims they use.
const podClaimIndex = "claim"

// podWatcher runs a single informer for the current Node's Pods, the same way
// kubelet does, to find the Pods that use any of the prepared ResourceClaims.
// The apiserver watch cache indexes Pods by spec.nodeName, so only the events
// of the node's own Pods are sent to the watcher.
// A nil *podWatcher is valid and does nothing.
type podWatcher struct {
	informer cache.SharedIndexInformer
	// onChange is called with the Pod's claims when the Pod starts or stops
	// using them, after the initial list of Pods is synced.
	onChange func(ctx context.Context, claims []types.NamespacedName)
	cancel   context.CancelFunc
}

func newPodWatcher(client coreclientset.Interface, nodeName string, onChange func(ctx context.Context, claims []types.NamespacedName)) *podWatcher {
	informer := coreinformers.NewFilteredPodInformer(client, metav1.NamespaceAll, 0,
		cache.Indexers{podClaimIndex: indexPodClaims},
		func(options *metav1.ListOptions) {
			options.FieldSelector = fields.OneTermEqualSelector("spec.nodeName", nodeName).String()
		})
	if err := informer.SetTransform(stripPod); err != nil {
		// Only happens when the informer is already started.
		klog.Errorf("Failed to set Pod informer transform: %v", err)
	}

	return &podWatcher{informer: informer, onChange: onChange}
}

// start runs the informer until stop is called, regardless of ctx cancellation.
func (w *podWatcher) start(ctx context.Context) error {
	if w == nil {
		return nil
	}

	ctx, w.cancel = context.WithCancel(context.WithoutCancel(ctx))
	if _, err := w.informer.AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(obj any, isInInitialList bool) {
			// Initial list is reported once, after the sync.
			if !isInInitialList {
				w.changed(ctx, nil, obj)
			}
		},
		UpdateFunc: func(oldObj, newObj any) { w.changed(ctx, oldObj, newObj) },
		DeleteFunc: func(obj any) { w.changed(ctx, obj, nil) },
	}); err != nil {
		w.cancel()
		return err
	}

	go w.informer.RunWithContext(ctx)
	go func() {
		if cache.WaitForCacheSync(ctx.Done(), w.informer.HasSynced) {
			klog.V(5).Info("Pods of the node are synced")
			w.onChange(ctx, nil)
		}
	}()

	return nil
}

func (w *podWatcher) stop() {
	if w == nil || w.cancel == nil {
		return
	}

	w.cancel()
}

// changed calls onChange when the claims used by the Pod changed.
func (w *podWatcher) changed(ctx context.Context, oldObj, newObj any) {
	oldClaims, newClaims := podObjClaims(oldObj), podObjClaims(newObj)
	if slices.Equal(oldClaims, newClaims) {
		// When the pod was replaced with new pod with same name - don't skip refresh.
		oldPod, oldOK := oldObj.(*corev1.Pod)
		newPod, newOK := newObj.(*corev1.Pod)
		if len(newClaims) == 0 || !oldOK || !newOK || oldPod.UID == newPod.UID {
			return
		}
	}

	claims := []types.NamespacedName{}
	for _, key := range append(oldClaims, newClaims...) {
		namespace, name, err := cache.SplitMetaNamespaceKey(key)
		if err == nil {
			claims = append(claims, types.NamespacedName{Namespace: namespace, Name: name})
		}
	}
	w.onChange(ctx, claims)
}

// claimPods returns the Pods that use the claim. Returns nil when the Pods of
// the node are not synced yet.
func (w *podWatcher) claimPods(namespace, name string) []claimPod {
	if w == nil || !w.informer.HasSynced() {
		return nil
	}

	objs, err := w.informer.GetIndexer().ByIndex(podClaimIndex, namespace+"/"+name)
	if err != nil {
		klog.Errorf("Failed to get Pods of claim %v/%v: %v", namespace, name, err)
		return nil
	}

	pods := []claimPod{}
	for _, obj := range objs {
		if pod, ok := obj.(*corev1.Pod); ok {
			pods = append(pods, claimPod{Namespace: pod.Namespace, Name: pod.Name, UID: string(pod.UID)})
		}
	}
	slices.SortFunc(pods, func(a, b claimPod) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})

	return pods
}

func indexPodClaims(obj any) ([]string, error) {
	return podObjClaims(obj), nil
}

// podObjClaims returns the sorted "namespace/name" keys of the ResourceClaims
// that the Pod uses, both the ones referenced in the Pod spec and the one
// generated for the extended resources backed by DRA. Finished Pods do not use
// their claims anymore.
func podObjClaims(obj any) []string {
	if tombstone, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		obj = tombstone.Obj
	}
	pod, ok := obj.(*corev1.Pod)
	if !ok || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return nil
	}

	claims := []string{}
	for i := range pod.Spec.ResourceClaims {
		// Claims generated from templates are known when the Pod status has them.
		name, _, err := resourceclaim.Name(pod, &pod.Spec.ResourceClaims[i])
		if err != nil || name == nil {
			continue
		}
		claims = append(claims, pod.Namespace+"/"+*name)
	}
	// Claim generated by the scheduler for the extended resource requests of
	// the containers, e.g. gpu.intel.com/xe, that are backed by DRA.
	if extended := pod.Status.ExtendedResourceClaimStatus; extended != nil && extended.ResourceClaimName != "" {
		claims = append(claims, pod.Namespace+"/"+extended.ResourceClaimName)
	}
	slices.Sort(claims)

	return slices.Compact(claims)
}

// stripPod keeps only the Pod fields that are needed to find the claims it uses,
// to keep the informer cache small.
func stripPod(obj any) (any, error) {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return obj, nil
	}

	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:       pod.Namespace,
			Name:            pod.Name,
			UID:             pod.UID,
			ResourceVersion: pod.ResourceVersion,
		},
		Spec: corev1.PodSpec{
			NodeName:       pod.Spec.NodeName,
			ResourceClaims: pod.Spec.ResourceClaims,
		},
		Status: corev1.PodStatus{
			Phase:                       pod.Status.Phase,
			ResourceClaimStatuses:       pod.Status.ResourceClaimStatuses,
			ExtendedResourceClaimStatus: pod.Status.ExtendedResourceClaimStatus,
		},
	}, nil
}
