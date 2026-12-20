/*
Copyright 2020 The Knative Authors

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

package conversion

import (
	"context"

	apixlisters "k8s.io/apiextensions-apiserver/pkg/client/listers/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
	"knative.dev/pkg/apis"
	apixclient "knative.dev/pkg/client/injection/apiextensions/client"
	crdinformer "knative.dev/pkg/client/injection/apiextensions/informers/apiextensions/v1/customresourcedefinition"
	generated "knative.dev/pkg/client/injection/apiextensions/reconciler/apiextensions/v1/customresourcedefinition"
	kubeclient "knative.dev/pkg/client/injection/kube/client"
	"knative.dev/pkg/controller"
	secretinformer "knative.dev/pkg/injection/clients/namespacedkube/informers/core/v1/secret"
	"knative.dev/pkg/logging"
	"knative.dev/pkg/system"
	"knative.dev/pkg/webhook"
	webhookinternal "knative.dev/pkg/webhook/internal"
)

// ConvertibleObject defines the functionality our API types
// are required to implement in order to be convertible from
// one version to another
//
// Optionally if the object implements apis.Defaultable the
// ConversionController will apply defaults before returning
// the response
type ConvertibleObject interface {
	// ConvertTo(ctx, to)
	// ConvertFrom(ctx, from)
	apis.Convertible

	// DeepCopyObject()
	// GetObjectKind() => SetGroupVersionKind(gvk)
	runtime.Object
}

// GroupKindConversion specifies how a specific Kind for a given
// group should be converted
type GroupKindConversion struct {
	// DefinitionName specifies the CustomResourceDefinition that should
	// be reconciled with by the controller.
	//
	// The conversion webhook configuration will be updated
	// when the CA bundle changes
	DefinitionName string

	// HubVersion specifies which version of the CustomResource supports
	// conversions to and from all types
	//
	// It is expected that the Zygotes map contains an entry for the
	// specified HubVersion
	HubVersion string

	// Zygotes contains a map of version strings (ie. v1, v2) to empty
	// ConvertibleObject objects
	//
	// During a conversion request these zygotes will be deep copied
	// and manipulated using the apis.Convertible interface
	Zygotes map[string]ConvertibleObject
}

// NewConversionController returns a K8s controller that will
// will reconcile CustomResourceDefinitions and update their
// conversion webhook attributes such as path & CA bundle.
//
// Additionally the controller's Reconciler implements
// webhook.ConversionController for the purposes of converting
// resources between different versions
func NewConversionController(
	ctx context.Context,
	path string,
	kinds map[schema.GroupKind]GroupKindConversion,
	withContext func(context.Context) context.Context,
) *controller.Impl {
	opts := []OptionFunc{
		WithPath(path),
		WithWrapContext(withContext),
		WithKinds(kinds),
	}

	return newController(ctx, opts...)
}

func newController(ctx context.Context, optsFunc ...OptionFunc) *controller.Impl {
	secretInformer := secretinformer.Get(ctx)
	crdInformer := crdinformer.Get(ctx)
	client := apixclient.Get(ctx)
	woptions := webhook.GetOptions(ctx)

	opts := &options{}

	for _, f := range optsFunc {
		f(opts)
	}

	r := &reconciler{
		kinds:       opts.kinds,
		path:        opts.path,
		secretName:  woptions.SecretName,
		withContext: opts.wc,

		client:       client,
		secretLister: secretInformer.Lister(),
	}

	logger := logging.FromContext(ctx)
	controllerOptions := woptions.ControllerOptions
	if controllerOptions == nil {
		const queueName = "ConversionWebhook"
		controllerOptions = &controller.ControllerOptions{WorkQueueName: queueName, Logger: logger.Named(queueName)}
	}
	keys := make([]types.NamespacedName, 0, len(opts.kinds))
	for _, kind := range opts.kinds {
		keys = append(keys, types.NamespacedName{Name: kind.DefinitionName})
	}
	c := controller.NewContext(ctx, newConversionReconciler(ctx, r, crdInformer.Lister(), controllerOptions.WorkQueueName, keys...), *controllerOptions)

	// Reconciler when the named CRDs change.
	for _, gkc := range opts.kinds {
		name := gkc.DefinitionName

		crdInformer.Informer().AddEventHandler(cache.FilteringResourceEventHandler{
			FilterFunc: controller.FilterWithName(name),
			Handler:    controller.HandleAll(c.Enqueue),
		})

		sentinel := c.EnqueueSentinel(types.NamespacedName{Name: name})

		// Reconcile when the cert bundle changes.
		secretInformer.Informer().AddEventHandler(cache.FilteringResourceEventHandler{
			FilterFunc: controller.FilterWithNameAndNamespace(system.Namespace(), woptions.SecretName),
			Handler:    controller.HandleAll(sentinel),
		})
	}

	return c
}

type conversionReconciler struct {
	*webhookinternal.ResourceReconciler
	*reconciler
}

func newConversionReconciler(ctx context.Context, r *reconciler, lister apixlisters.CustomResourceDefinitionLister, queueName string, keys ...types.NamespacedName) *conversionReconciler {
	recorder := controller.GetEventRecorder(ctx)
	if recorder == nil {
		recorder = webhookinternal.EventRecorder(ctx, kubeclient.Get(ctx), queueName)
	}
	inner := generated.NewReconciler(ctx, logging.FromContext(ctx), r.client, lister, recorder, r)
	return &conversionReconciler{webhookinternal.NewResourceReconciler(inner, keys...), r}
}
