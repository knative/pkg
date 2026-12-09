/*
Copyright 2026 The Knative Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package internal

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	typedcorev1 "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/tools/record"
	"knative.dev/pkg/controller"
	"knative.dev/pkg/reconciler"
)

// ResourceReconciler scopes a generated reconciler to the configured webhook resources.
type ResourceReconciler struct {
	controller.Reconciler
	reconciler.LeaderAware
	keys map[string]types.NamespacedName
}

// NewResourceReconciler wraps a generated, leader-aware reconciler.
func NewResourceReconciler(generated controller.Reconciler, keys ...types.NamespacedName) *ResourceReconciler {
	configured := make(map[string]types.NamespacedName, len(keys))
	for _, key := range keys {
		queueKey := key.Name
		if key.Namespace != "" {
			queueKey = key.String()
		}
		configured[queueKey] = key
	}
	return &ResourceReconciler{
		Reconciler:  generated,
		LeaderAware: generated.(reconciler.LeaderAware),
		keys:        configured,
	}
}

// Promote activates the generated reconciler and queues only configured resources.
func (r *ResourceReconciler) Promote(bucket reconciler.Bucket, enqueue func(reconciler.Bucket, types.NamespacedName)) error {
	if err := r.LeaderAware.Promote(bucket, nil); err != nil {
		return err
	}
	if enqueue != nil {
		for _, key := range r.keys {
			enqueue(bucket, key)
		}
	}
	return nil
}

// Reconcile delegates configured keys to the generated reconciler.
func (r *ResourceReconciler) Reconcile(ctx context.Context, key string) error {
	if _, ok := r.keys[key]; !ok {
		return nil
	}
	return r.Reconciler.Reconcile(ctx, key)
}

// EventRecorder reuses an injected recorder or creates one bound to the controller context.
func EventRecorder(ctx context.Context, client kubernetes.Interface, name string) record.EventRecorder {
	if recorder := controller.GetEventRecorder(ctx); recorder != nil {
		return recorder
	}
	broadcaster := record.NewBroadcaster(record.WithContext(ctx))
	broadcaster.StartRecordingToSink(&typedcorev1.EventSinkImpl{Interface: client.CoreV1().Events("")})
	return broadcaster.NewRecorder(scheme.Scheme, corev1.EventSource{Component: name})
}
