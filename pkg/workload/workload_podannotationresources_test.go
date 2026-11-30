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

package workload

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation/field"

	config "sigs.k8s.io/kueue/apis/config/v1beta2"
	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/pkg/features"
	"sigs.k8s.io/kueue/pkg/resources"
	utiltesting "sigs.k8s.io/kueue/pkg/util/testing"
	utiltestingapi "sigs.k8s.io/kueue/pkg/util/testing/v1beta2"
)

func TestNewInfoWithPodAnnotationResources(t *testing.T) {
	const (
		gpuMemoryAnnotation  = "gpu-memory"
		cardMemoryAnnotation = "example.com/gpu-card-memory"
		gpuMemory            = corev1.ResourceName("example.com/gpu-memory")
		cardMemory           = corev1.ResourceName("example.com/gpu-card-memory")
		gpu                  = corev1.ResourceName("example.com/gpu")
	)
	gpuMemoryMapping := []config.PodAnnotationResource{{
		Annotation: gpuMemoryAnnotation,
		Resource:   gpuMemory,
	}}
	annotationPath := func(podSet int, annotation string) *field.Path {
		return PodSetsPath.Index(podSet).Child("template", "metadata", "annotations").Key(annotation)
	}

	cases := map[string]struct {
		podSets     []kueue.PodSet
		infoOptions []InfoOption
		gateOff     bool
		// wantRequests is the per-pod request of each PodSet, in order.
		wantRequests []map[corev1.ResourceName]int64
		wantErrors   field.ErrorList
	}{
		"annotation value is requested under the mapped resource": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 3).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			infoOptions: []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			wantRequests: []map[corev1.ResourceName]int64{{
				corev1.ResourceCPU: 1000,
				gpuMemory:          2000,
			}},
		},
		"only the PodSets carrying the annotation request the resource": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("head", 1).
					Request(corev1.ResourceCPU, "1").
					Obj(),
				*utiltestingapi.MakePodSet("workers", 2).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			infoOptions: []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			wantRequests: []map[corev1.ResourceName]int64{
				{corev1.ResourceCPU: 1000},
				{corev1.ResourceCPU: 1000, gpuMemory: 2000},
			},
		},
		"annotation is ignored when the feature gate is disabled": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			infoOptions:  []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			gateOff:      true,
			wantRequests: []map[corev1.ResourceName]int64{{corev1.ResourceCPU: 1000}},
		},
		"annotation is ignored when it is not mapped": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			wantRequests: []map[corev1.ResourceName]int64{{corev1.ResourceCPU: 1000}},
		},
		"annotation value adds to a container request for the same resource": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(gpuMemory, "500").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			infoOptions:  []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			wantRequests: []map[corev1.ResourceName]int64{{gpuMemory: 2500}},
		},
		"annotation resource is an input to resource transformations": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(gpu, "2").
					Annotations(map[string]string{cardMemoryAnnotation: "81920"}).
					Obj(),
			},
			infoOptions: []InfoOption{
				WithPodAnnotationResources([]config.PodAnnotationResource{{
					Annotation: cardMemoryAnnotation,
					Resource:   cardMemory,
				}}),
				WithResourceTransformations([]config.ResourceTransformation{
					{
						Input:      gpu,
						Strategy:   new(config.Replace),
						MultiplyBy: cardMemory,
						Outputs:    corev1.ResourceList{gpuMemory: resource.MustParse("1")},
					},
					{
						Input:    cardMemory,
						Strategy: new(config.Replace),
					},
				}),
			},
			wantRequests: []map[corev1.ResourceName]int64{{gpuMemory: 2 * 81920}},
		},
		"annotation resource is dropped when its prefix is excluded": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
					Obj(),
			},
			infoOptions: []InfoOption{
				WithPodAnnotationResources(gpuMemoryMapping),
				WithExcludedResourcePrefixes([]string{"example.com/"}),
			},
			wantRequests: []map[corev1.ResourceName]int64{{corev1.ResourceCPU: 1000}},
		},
		"unparseable annotation value is reported and requests nothing": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("main", 1).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "lots"}).
					Obj(),
			},
			infoOptions:  []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			wantRequests: []map[corev1.ResourceName]int64{{corev1.ResourceCPU: 1000}},
			wantErrors: field.ErrorList{
				field.Invalid(annotationPath(0, gpuMemoryAnnotation), "lots", ""),
			},
		},
		"negative annotation value is reported and requests nothing": {
			podSets: []kueue.PodSet{
				*utiltestingapi.MakePodSet("head", 1).
					Request(corev1.ResourceCPU, "1").
					Obj(),
				*utiltestingapi.MakePodSet("workers", 1).
					Request(corev1.ResourceCPU, "1").
					Annotations(map[string]string{gpuMemoryAnnotation: "-5"}).
					Obj(),
			},
			infoOptions: []InfoOption{WithPodAnnotationResources(gpuMemoryMapping)},
			wantRequests: []map[corev1.ResourceName]int64{
				{corev1.ResourceCPU: 1000},
				{corev1.ResourceCPU: 1000},
			},
			wantErrors: field.ErrorList{
				field.Invalid(annotationPath(1, gpuMemoryAnnotation), "-5", ""),
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, log := utiltesting.ContextWithLog(t)
			features.SetFeatureGateDuringTest(t, features.PodAnnotationResources, !tc.gateOff)
			wl := utiltestingapi.MakeWorkload("wl", "ns").PodSets(tc.podSets...).Obj()

			info := NewInfo(log, wl, tc.infoOptions...)

			gotRequests := make([]resources.Requests, 0, len(info.TotalRequests))
			for i := range info.TotalRequests {
				gotRequests = append(gotRequests, info.TotalRequests[i].PerPodRequests)
			}
			wantRequests := make([]resources.Requests, 0, len(tc.wantRequests))
			for _, want := range tc.wantRequests {
				wantRequests = append(wantRequests, resources.NewRequestsFromMap(want))
			}
			if diff := cmp.Diff(wantRequests, gotRequests, cmp.Comparer(resources.Equal)); diff != "" {
				t.Errorf("Unexpected per-pod requests (-want,+got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.wantErrors, info.PodAnnotationResourceErrors, cmpopts.IgnoreFields(field.Error{}, "Detail")); diff != "" {
				t.Errorf("Unexpected annotation errors (-want,+got):\n%s", diff)
			}
		})
	}
}

func TestPodAnnotationResourceErrorsFollowTheWorkload(t *testing.T) {
	_, log := utiltesting.ContextWithLog(t)
	features.SetFeatureGateDuringTest(t, features.PodAnnotationResources, true)
	opts := []InfoOption{WithPodAnnotationResources([]config.PodAnnotationResource{{
		Annotation: "gpu-memory",
		Resource:   "example.com/gpu-memory",
	}})}
	invalid := utiltestingapi.MakeWorkload("wl", "ns").
		PodSets(*utiltestingapi.MakePodSet("main", 1).
			Annotations(map[string]string{"gpu-memory": "lots"}).
			Obj()).
		Obj()
	info := NewInfo(log, invalid, opts...)
	if len(info.PodAnnotationResourceErrors) != 1 {
		t.Fatalf("Expected one annotation error, got %v", info.PodAnnotationResourceErrors)
	}

	fixed := invalid.DeepCopy()
	fixed.Spec.PodSets[0].Template.Annotations["gpu-memory"] = "2000"
	info.Update(log, fixed, opts...)

	if len(info.PodAnnotationResourceErrors) != 0 {
		t.Errorf("Expected the error to clear once the annotation is valid, got %v", info.PodAnnotationResourceErrors)
	}
}

func TestValidateResourcesReportsPodAnnotationResourceErrors(t *testing.T) {
	_, log := utiltesting.ContextWithLog(t)
	features.SetFeatureGateDuringTest(t, features.PodAnnotationResources, true)
	wl := utiltestingapi.MakeWorkload("wl", "ns").
		PodSets(*utiltestingapi.MakePodSet("main", 1).
			Request(corev1.ResourceCPU, "1").
			Annotations(map[string]string{"gpu-memory": "lots"}).
			Obj()).
		Obj()
	info := NewInfo(log, wl, WithPodAnnotationResources([]config.PodAnnotationResource{{
		Annotation: "gpu-memory",
		Resource:   "example.com/gpu-memory",
	}}))

	errs := ValidateResources(info)

	want := field.ErrorList{field.Invalid(
		PodSetsPath.Index(0).Child("template", "metadata", "annotations").Key("gpu-memory"), "lots", "",
	)}
	if diff := cmp.Diff(want, errs, cmpopts.IgnoreFields(field.Error{}, "Detail")); diff != "" {
		t.Errorf("Unexpected validation errors (-want,+got):\n%s", diff)
	}
}
