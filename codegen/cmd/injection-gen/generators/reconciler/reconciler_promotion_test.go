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

package reconciler

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"text/template"

	"k8s.io/gengo/v2/types"
)

func TestPromotionClassFilter(t *testing.T) {
	const classFilter = "if resourceClass, found := lookupClass(elt.GetAnnotations()); !found || resourceClass != classValue { continue }"
	for _, constructor := range []struct {
		name, source, wantFilter string
	}{
		{"NewImpl", reconcilerControllerNewImpl, "if promoteFilterFunc != nil { if ok := promoteFilterFunc(elt); !ok { continue } } else " + classFilter},
		{"NewReconciler", reconcilerNewReconciler, classFilter},
	} {
		t.Run(constructor.name, func(t *testing.T) {
			tmpl := template.Must(template.New(constructor.name).Funcs(template.FuncMap{
				"raw":                func(any) string { return "placeholder" },
				"lowercaseSingular":  func(any) string { return "bar" },
				"allLowercasePlural": func(any) string { return "bars" },
			}).Parse(constructor.source))

			for _, tc := range []struct {
				name    string
				classes []string
			}{
				{name: "classless"},
				{name: "single class key", classes: []string{"example.com/class"}},
				{name: "multiple class keys", classes: []string{"example.com/class", "example.com/legacy-class"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					var rendered strings.Builder
					rendered.WriteString("package generated\n")
					if err := tmpl.Execute(&rendered, map[string]any{
						"type":     types.Type{Name: types.Name{Name: "Bar"}},
						"group":    "example.com",
						"hasClass": len(tc.classes) > 0,
						"classes":  tc.classes,
					}); err != nil {
						t.Fatal(err)
					}
					if _, err := parser.ParseFile(token.NewFileSet(), "generated.go", rendered.String(), 0); err != nil {
						t.Fatalf("parse generated constructor: %v", err)
					}

					source := strings.Join(strings.Fields(rendered.String()), " ")
					if len(tc.classes) == 0 {
						if strings.Contains(source, "lookupClass(") {
							t.Fatal("classless constructor filters objects by class on promotion")
						}
					} else if !strings.Contains(source, constructor.wantFilter) {
						t.Fatalf("generated constructor is missing the promotion filter %q", constructor.wantFilter)
					}
				})
			}
		})
	}
}
