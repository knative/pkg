/*
Copyright 2025 The Knative Authors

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

package metrics

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"k8s.io/utils/ptr"
)

func TestNewFromMap(t *testing.T) {
	got, err := NewFromMap(nil)
	want := DefaultConfig()

	if err != nil {
		t.Error("unexpected error:", err)
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Error("unexpected diff (-want +got): ", diff)
	}
}

func TestNewFromMapBadInput(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
	}{{
		name: "unexpected endpoint set",
		m:    map[string]string{"metrics-endpoint": "https://blah.example.com"},
	}, {
		name: "missing endpoint",
		m:    map[string]string{"metrics-protocol": "grpc"},
	}, {
		name: "unsupported protocol",
		m:    map[string]string{"metrics-protocol": "bad-protocol"},
	}, {
		name: "bad export interval - negative number",
		m:    map[string]string{"metrics-export-interval": "-1s"},
	}, {
		name: "bad export interval - not an integer",
		m:    map[string]string{"metrics-export-interval": "bad-interval"},
	}, {
		name: "non-integer cardinality limit",
		m:    map[string]string{"metrics-cardinality-limit": "bad-limit"},
	}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewFromMap(tc.m); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

func TestCardinalityLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		data map[string]string
		want *int
	}{{
		name: "default",
	}, {
		name: "unlimited",
		data: map[string]string{"metrics-cardinality-limit": "0"},
		want: ptr.To(0),
	}, {
		name: "negative is unlimited",
		data: map[string]string{"metrics-cardinality-limit": "-1"},
		want: ptr.To(-1),
	}, {
		name: "custom",
		data: map[string]string{"metrics-cardinality-limit": "5000"},
		want: ptr.To(5000),
	}} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewFromMap(tc.data)
			if err != nil {
				t.Fatal("unexpected error:", err)
			}
			if diff := cmp.Diff(tc.want, got.CardinalityLimit); diff != "" {
				t.Errorf("CardinalityLimit mismatch (-want +got): %s", diff)
			}
		})
	}
}

func TestCardinalityLimitJSON(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit *int
		want  string
	}{{
		name: "unset",
		want: `{}`,
	}, {
		name:  "unlimited",
		limit: ptr.To(0),
		want:  `{"cardinalityLimit":0}`,
	}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{CardinalityLimit: tc.limit}
			data, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tc.want {
				t.Errorf("JSON = %s, want %s", data, tc.want)
			}
			var got Config
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(cfg, got); diff != "" {
				t.Errorf("round trip mismatch (-want +got): %s", diff)
			}
		})
	}
}

func TestNewFromMapWithPrefix(t *testing.T) {
	got, err := NewFromMapWithPrefix("request-", map[string]string{
		"request-metrics-protocol":          ProtocolGRPC,
		"request-metrics-endpoint":          "https://blah.example.com",
		"request-metrics-export-interval":   "15s",
		"request-metrics-cardinality-limit": "10000",
	})
	if err != nil {
		t.Error("unexpected error", err)
	}

	want := Config{
		Protocol:         ProtocolGRPC,
		Endpoint:         "https://blah.example.com",
		ExportInterval:   15 * time.Second,
		CardinalityLimit: ptr.To(10000),
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Error("unexpected diff (-want +got): ", diff)
	}
}
