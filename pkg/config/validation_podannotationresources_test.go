/*
Copyright The Kubernetes Authors.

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

package config

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"k8s.io/apimachinery/pkg/util/validation/field"

	configapi "sigs.k8s.io/kueue/apis/config/v1beta2"
	"sigs.k8s.io/kueue/pkg/features"
)

func TestValidatePodAnnotationResources(t *testing.T) {
	testCases := map[string]struct {
		mappings []configapi.PodAnnotationResource
		gateOff  bool
		wantErr  field.ErrorList
	}{
		"no mappings": {},
		"no mappings with the feature gate disabled": {
			gateOff: true,
		},
		"valid mappings": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "example.com/gpu-memory"},
				{Annotation: "example.com/card-memory", Resource: "example.com/card-memory"},
			},
		},
		"two annotations may map to the same resource": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "example.com/gpu-memory"},
				{Annotation: "example.com/gpu-memory", Resource: "example.com/gpu-memory"},
			},
		},
		"mappings require the feature gate": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "example.com/gpu-memory"},
			},
			gateOff: true,
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeForbidden, Field: "resources.podAnnotationResources"},
			},
		},
		"missing annotation": {
			mappings: []configapi.PodAnnotationResource{
				{Resource: "example.com/gpu-memory"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeRequired, Field: "resources.podAnnotationResources[0].annotation"},
			},
		},
		"invalid annotation key": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "not a key", Resource: "example.com/gpu-memory"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeInvalid, Field: "resources.podAnnotationResources[0].annotation"},
			},
		},
		"duplicate annotation": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "example.com/gpu-memory"},
				{Annotation: "gpu-memory", Resource: "example.com/other"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeDuplicate, Field: "resources.podAnnotationResources[1].annotation"},
			},
		},
		"missing resource": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeRequired, Field: "resources.podAnnotationResources[0].resource"},
			},
		},
		"invalid resource name": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "not a resource"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeInvalid, Field: "resources.podAnnotationResources[0].resource"},
			},
		},
		"resource must not be the reserved pods name": {
			mappings: []configapi.PodAnnotationResource{
				{Annotation: "gpu-memory", Resource: "pods"},
			},
			wantErr: field.ErrorList{
				&field.Error{Type: field.ErrorTypeInvalid, Field: "resources.podAnnotationResources[0].resource"},
			},
		},
	}
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			features.SetFeatureGateDuringTest(t, features.PodAnnotationResources, !tc.gateOff)
			cfg := &configapi.Configuration{Resources: &configapi.Resources{PodAnnotationResources: tc.mappings}}

			got := validatePodAnnotationResources(cfg)

			if diff := cmp.Diff(tc.wantErr, got, cmpopts.IgnoreFields(field.Error{}, "BadValue", "Detail")); diff != "" {
				t.Errorf("validatePodAnnotationResources() returned unexpected error (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestValidatePodAnnotationResourcesWithoutResources(t *testing.T) {
	if got := validatePodAnnotationResources(&configapi.Configuration{}); len(got) != 0 {
		t.Errorf("validatePodAnnotationResources() = %v, want no errors", got)
	}
}
