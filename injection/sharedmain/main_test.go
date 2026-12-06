/*
Copyright 2021 The Knative Authors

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

package sharedmain

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"go.uber.org/zap/zapcore"
	"k8s.io/client-go/rest"

	"knative.dev/pkg/configmap"
	"knative.dev/pkg/controller"
	"knative.dev/pkg/injection"
	"knative.dev/pkg/leaderelection"
	"knative.dev/pkg/logging"
	"knative.dev/pkg/observability"
	"knative.dev/pkg/reconciler"
)

type startupWatcher struct {
	configmap.Watcher
	stop <-chan struct{}
}

func (w *startupWatcher) Start(stop <-chan struct{}) error {
	w.stop = stop
	return nil
}

func TestStartConfigMapWatcherForDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	watcher := &startupWatcher{}
	stop, err := startConfigMapWatcherForDrain(ctx, watcher)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	cancel()
	select {
	case <-watcher.stop:
		t.Fatal("watcher stopped before draining completed")
	default:
	}

	stop()
	select {
	case <-watcher.stop:
	default:
		t.Fatal("explicit stop did not stop watcher")
	}
}

type leaderAwareReconciler struct {
	reconciler.LeaderAwareFuncs
}

func (*leaderAwareReconciler) Reconcile(context.Context, string) error { return nil }

func TestMainWithConfigReturnsOnControllerError(t *testing.T) {
	t.Setenv("SYSTEM_NAMESPACE", "knative-testing")
	t.Setenv("PROFILING_PORT", "0")

	// The probe server is what kept MainWithConfig from returning. If it cannot
	// bind its port, it fails too and the test would pass without the fix.
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", injection.HealthCheckDefaultPort))
	if err != nil {
		t.Skipf("probe port is in use: %v", err)
	}
	ln.Close()

	// A minimal API server: the version check, missing config maps, and an
	// empty config map watch.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/version":
			w.Write([]byte(`{"major":"1","minor":"99","gitVersion":"v1.99.0"}`))
		case r.URL.Query().Get("watch") == "true":
			w.Write([]byte(`{"type":"BOOKMARK","object":{"kind":"ConfigMap","apiVersion":"v1","metadata":{"resourceVersion":"1","annotations":{"k8s.io/initial-events-end":"true"}}}}` + "\n"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case strings.HasSuffix(r.URL.Path, "/configmaps"):
			w.Write([]byte(`{"kind":"ConfigMapList","apiVersion":"v1","metadata":{"resourceVersion":"1"},"items":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"NotFound","code":404}`))
		}
	}))
	t.Cleanup(srv.Close)

	// leaseDuration not greater than renewDeadline makes building the elector,
	// and so the controller, fail.
	ctx := leaderelection.WithConfig(t.Context(), &leaderelection.Config{
		Buckets:       1,
		LeaseDuration: 10 * time.Second,
		RenewDeadline: 40 * time.Second,
		RetryPeriod:   2 * time.Second,
	})
	ctor := func(ctx context.Context, _ configmap.Watcher) *controller.Impl {
		return controller.NewContext(ctx, &leaderAwareReconciler{}, controller.ControllerOptions{
			WorkQueueName: "test",
			Logger:        logging.FromContext(ctx),
		})
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		MainWithConfig(ctx, "test", &rest.Config{Host: srv.URL}, ctor)
	}()
	// t.Context() is canceled before cleanup, so MainWithConfig returns even
	// after a timeout; wait for it before the server closes.
	t.Cleanup(func() { <-done })

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("MainWithConfig did not return after a controller failed")
	}
}

func TestEnabledControllers(t *testing.T) {
	tests := []struct {
		name                string
		disabledControllers []string
		ctors               []injection.NamedControllerConstructor
		wantNames           []string
	}{{
		name:                "zero",
		disabledControllers: []string{"foo"},
		ctors:               []injection.NamedControllerConstructor{{Name: "bar"}},
		wantNames:           []string{"bar"},
	}, {
		name:                "one",
		disabledControllers: []string{"foo"},
		ctors:               []injection.NamedControllerConstructor{{Name: "foo"}},
		wantNames:           []string{},
	}, {
		name:                "two",
		disabledControllers: []string{"foo"},
		ctors: []injection.NamedControllerConstructor{
			{Name: "foo"},
			{Name: "bar"},
		},
		wantNames: []string{"bar"},
	}}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := enabledControllers(tt.disabledControllers, tt.ctors)
			if diff := cmp.Diff(tt.wantNames, namesOf(got)); diff != "" {
				t.Error("(-want, +got)", diff)
			}
		})
	}
}

func namesOf(ctors []injection.NamedControllerConstructor) []string {
	names := make([]string, 0, len(ctors))
	for _, x := range ctors {
		names = append(names, x.Name)
	}
	return names
}

func TestWithLoggingConfig(t *testing.T) {
	want := &logging.Config{
		LoggingLevel: map[string]zapcore.Level{
			"foo": zapcore.DebugLevel,
		},
	}
	ctx := logging.WithConfig(context.Background(), want)

	got, err := GetLoggingConfig(ctx)
	if err != nil {
		t.Fatalf("GetLoggingConfig() = %v", err)
	}
	if diff := cmp.Diff(got, want); diff != "" {
		t.Errorf("(-got, +want) = %s", diff)
	}
}

func TestWithLeaderElectionConfig(t *testing.T) {
	want := &leaderelection.Config{
		Buckets: 12,
	}
	ctx := leaderelection.WithConfig(context.Background(), want)

	got, err := GetLeaderElectionConfig(ctx)
	if err != nil {
		t.Fatalf("GetLeaderElectionConfig() = %v", err)
	}
	if diff := cmp.Diff(got, want); diff != "" {
		t.Errorf("(-got, +want) = %s", diff)
	}
}

func TestWithObservabilityConfig(t *testing.T) {
	want := &observability.Config{
		Tracing: observability.TracingConfig{
			Protocol: "some-protocol",
		},
	}
	ctx := observability.WithConfig(context.Background(), want)

	got, err := GetObservabilityConfig(ctx)
	if err != nil {
		t.Fatalf("GetObservabilityConfig() = %v", err)
	}
	if diff := cmp.Diff(got, want); diff != "" {
		t.Errorf("(-got, +want) = %s", diff)
	}
}
