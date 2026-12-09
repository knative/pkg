/*
Copyright 2019 The Knative Authors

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

package configmaps

import (
	"context"
	"reflect"

	// Injection stuff
	kubeclient "knative.dev/pkg/client/injection/kube/client"
	vwhinformer "knative.dev/pkg/client/injection/kube/informers/admissionregistration/v1/validatingwebhookconfiguration"
	vwhreconciler "knative.dev/pkg/client/injection/kube/reconciler/admissionregistration/v1/validatingwebhookconfiguration"
	secretinformer "knative.dev/pkg/injection/clients/namespacedkube/informers/core/v1/secret"
	"knative.dev/pkg/logging"

	"k8s.io/apimachinery/pkg/types"
	admissionlisters "k8s.io/client-go/listers/admissionregistration/v1"
	"k8s.io/client-go/tools/cache"
	"knative.dev/pkg/configmap"
	"knative.dev/pkg/controller"
	"knative.dev/pkg/system"
	"knative.dev/pkg/webhook"
	webhookinternal "knative.dev/pkg/webhook/internal"
)

// NewAdmissionController constructs a reconciler
func NewAdmissionController(
	ctx context.Context,
	name, path string,
	constructors configmap.Constructors,
) *controller.Impl {
	client := kubeclient.Get(ctx)
	vwhInformer := vwhinformer.Get(ctx)
	secretInformer := secretinformer.Get(ctx)
	options := webhook.GetOptions(ctx)

	// if this environment variable is set, it overrides the value in the Options
	disableNamespaceOwnership := webhook.DisableNamespaceOwnershipFromEnv()
	if disableNamespaceOwnership != nil {
		options.DisableNamespaceOwnership = *disableNamespaceOwnership
	}

	wh := &reconciler{
		path: path,

		constructors:              make(map[string]reflect.Value),
		secretName:                options.SecretName,
		disableNamespaceOwnership: options.DisableNamespaceOwnership,

		client:       client,
		secretlister: secretInformer.Lister(),
	}

	for configName, constructor := range constructors {
		wh.registerConfig(configName, constructor)
	}

	c := controller.NewContext(ctx, newAdmissionReconciler(ctx, name, wh, vwhInformer.Lister()),
		controller.ControllerOptions{WorkQueueName: queueName, Logger: logging.FromContext(ctx).Named(queueName)})
	handler := controller.HandleAll(c.EnqueueSentinel(types.NamespacedName{Name: name}))

	// Reconcile when the named ValidatingWebhookConfiguration changes.
	vwhInformer.Informer().AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: controller.FilterWithName(name),
		Handler:    handler,
	})

	// Reconcile when the cert bundle changes.
	secretInformer.Informer().AddEventHandler(cache.FilteringResourceEventHandler{
		FilterFunc: controller.FilterWithNameAndNamespace(system.Namespace(), wh.secretName),
		Handler:    handler,
	})

	return c
}

const queueName = "ConfigMapWebhook"

// admissionReconciler keeps the HTTP handler visible to sharedmain while
// delegating Kubernetes reconciliation and leadership to the generated code.
type admissionReconciler struct {
	*webhookinternal.ResourceReconciler
	*reconciler
}

func newAdmissionReconciler(ctx context.Context, name string, wh *reconciler, lister admissionlisters.ValidatingWebhookConfigurationLister) *admissionReconciler {
	recorder := webhookinternal.EventRecorder(ctx, wh.client, queueName)
	generated := vwhreconciler.NewReconciler(ctx, logging.FromContext(ctx), wh.client, lister, recorder, wh)
	return &admissionReconciler{webhookinternal.NewResourceReconciler(generated, types.NamespacedName{Name: name}), wh}
}
