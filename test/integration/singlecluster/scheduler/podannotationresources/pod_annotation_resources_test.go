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

package podannotationresources

import (
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	apimeta "k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	config "sigs.k8s.io/kueue/apis/config/v1beta2"
	kueue "sigs.k8s.io/kueue/apis/kueue/v1beta2"
	"sigs.k8s.io/kueue/pkg/features"
	utiltestingapi "sigs.k8s.io/kueue/pkg/util/testing/v1beta2"
	"sigs.k8s.io/kueue/test/util/behavioral"
	"sigs.k8s.io/kueue/test/util/behavioral/integration"
)

const (
	gpuMemoryAnnotation  = "gpu-memory"
	cardMemoryAnnotation = "example.com/gpu-card-memory"

	gpuResource        corev1.ResourceName = "example.com/gpu"
	gpuMemoryResource  corev1.ResourceName = "example.com/gpu-memory"
	cardMemoryResource corev1.ResourceName = "example.com/gpu-card-memory"
)

var _ = ginkgo.Describe("Pod Annotation Resources", ginkgo.Ordered, ginkgo.ContinueOnFailure, func() {
	var (
		defaultFlavor *kueue.ResourceFlavor
		ns            *corev1.Namespace
		clusterQueue  *kueue.ClusterQueue
		localQueue    *kueue.LocalQueue
	)

	ginkgo.BeforeAll(func() {
		mappings := []config.PodAnnotationResource{
			{Annotation: gpuMemoryAnnotation, Resource: gpuMemoryResource},
			{Annotation: cardMemoryAnnotation, Resource: cardMemoryResource},
		}
		transformations := []config.ResourceTransformation{
			{
				Input:      gpuResource,
				Strategy:   new(config.Replace),
				MultiplyBy: cardMemoryResource,
				Outputs:    corev1.ResourceList{gpuMemoryResource: resource.MustParse("1")},
			},
			{
				Input:    cardMemoryResource,
				Strategy: new(config.Replace),
			},
		}
		fwk.StartManager(ctx, cfg, managerAndSchedulerSetup(mappings, transformations))
	})

	ginkgo.BeforeEach(func() {
		features.SetFeatureGateDuringTest(ginkgo.GinkgoTB(), features.PodAnnotationResources, true)

		defaultFlavor = utiltestingapi.MakeResourceFlavor("default").Obj()
		behavioral.MustCreate(ctx, k8sClient, defaultFlavor)

		ns = behavioral.CreateNamespaceFromPrefixWithLog(ctx, k8sClient, "pod-annotation-resources-")

		clusterQueue = utiltestingapi.MakeClusterQueue("test-cq").
			ResourceGroup(
				*utiltestingapi.MakeFlavorQuotas("default").
					Resource(corev1.ResourceCPU, "100").
					Resource(gpuMemoryResource, "200000").
					Obj(),
			).Obj()
		behavioral.MustCreate(ctx, k8sClient, clusterQueue)

		localQueue = utiltestingapi.MakeLocalQueue("test-lq", ns.Name).ClusterQueue(clusterQueue.Name).Obj()
		behavioral.MustCreate(ctx, k8sClient, localQueue)
	})

	ginkgo.AfterEach(func() {
		gomega.Expect(behavioral.DeleteNamespace(ctx, k8sClient, ns)).To(gomega.Succeed())
		behavioral.ExpectObjectToBeDeleted(ctx, k8sClient, clusterQueue, true)
		behavioral.ExpectObjectToBeDeleted(ctx, k8sClient, defaultFlavor, true)
	})

	ginkgo.AfterAll(func() {
		fwk.StopManager(ctx)
	})

	expectResourceUsage := func(wl *kueue.Workload, want corev1.ResourceList) {
		ginkgo.GinkgoHelper()
		createdWorkload := &kueue.Workload{}
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(wl), createdWorkload)).To(gomega.Succeed())
			g.Expect(createdWorkload.Status.Admission).NotTo(gomega.BeNil())
			g.Expect(createdWorkload.Status.Admission.PodSetAssignments[0].ResourceUsage).To(gomega.BeComparableTo(want))
		}, behavioral.Timeout, behavioral.Interval).Should(gomega.Succeed())
	}

	ginkgo.It("should charge the annotation value of every pod against the quota", func() {
		wl := utiltestingapi.MakeWorkload("annotated-wl", ns.Name).
			Queue(kueue.LocalQueueName(localQueue.Name)).
			PodSets(*utiltestingapi.MakePodSet(kueue.DefaultPodSetName, 3).
				Request(corev1.ResourceCPU, "1").
				Annotations(map[string]string{gpuMemoryAnnotation: "2000"}).
				Obj()).
			Obj()
		behavioral.MustCreate(ctx, k8sClient, wl)

		behavioral.ExpectWorkloadsToBeAdmitted(ctx, k8sClient, wl)
		expectResourceUsage(wl, corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("3"),
			gpuMemoryResource:  resource.MustParse("6000"),
		})
	})

	ginkgo.It("should keep a workload pending when its annotation exceeds the remaining quota", func() {
		first := utiltestingapi.MakeWorkload("first-wl", ns.Name).
			Queue(kueue.LocalQueueName(localQueue.Name)).
			PodSets(*utiltestingapi.MakePodSet(kueue.DefaultPodSetName, 1).
				Request(corev1.ResourceCPU, "1").
				Annotations(map[string]string{gpuMemoryAnnotation: "150000"}).
				Obj()).
			Obj()
		behavioral.MustCreate(ctx, k8sClient, first)
		behavioral.ExpectWorkloadsToBeAdmitted(ctx, k8sClient, first)

		second := utiltestingapi.MakeWorkload("second-wl", ns.Name).
			Queue(kueue.LocalQueueName(localQueue.Name)).
			PodSets(*utiltestingapi.MakePodSet(kueue.DefaultPodSetName, 1).
				Request(corev1.ResourceCPU, "1").
				Annotations(map[string]string{gpuMemoryAnnotation: "100000"}).
				Obj()).
			Obj()
		behavioral.MustCreate(ctx, k8sClient, second)
		behavioral.ExpectWorkloadsToBePending(ctx, k8sClient, second)

		ginkgo.By("Releasing the quota held by the first workload")
		integration.FinishWorkloads(ctx, k8sClient, first)
		behavioral.ExpectWorkloadsToBeAdmitted(ctx, k8sClient, second)
	})

	ginkgo.It("should multiply a container request by an annotation value through a transformation", func() {
		wl := utiltestingapi.MakeWorkload("devices-wl", ns.Name).
			Queue(kueue.LocalQueueName(localQueue.Name)).
			PodSets(*utiltestingapi.MakePodSet(kueue.DefaultPodSetName, 1).
				Request(gpuResource, "2").
				Annotations(map[string]string{cardMemoryAnnotation: "81920"}).
				Obj()).
			Obj()
		behavioral.MustCreate(ctx, k8sClient, wl)

		behavioral.ExpectWorkloadsToBeAdmitted(ctx, k8sClient, wl)
		expectResourceUsage(wl, corev1.ResourceList{
			gpuMemoryResource: resource.MustParse("163840"),
		})
	})

	ginkgo.It("should not admit a workload whose annotation is not a quantity", func() {
		wl := utiltestingapi.MakeWorkload("invalid-wl", ns.Name).
			Queue(kueue.LocalQueueName(localQueue.Name)).
			PodSets(*utiltestingapi.MakePodSet(kueue.DefaultPodSetName, 1).
				Request(corev1.ResourceCPU, "1").
				Annotations(map[string]string{gpuMemoryAnnotation: "lots"}).
				Obj()).
			Obj()
		behavioral.MustCreate(ctx, k8sClient, wl)

		createdWorkload := &kueue.Workload{}
		gomega.Eventually(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(wl), createdWorkload)).To(gomega.Succeed())
			cond := apimeta.FindStatusCondition(createdWorkload.Status.Conditions, kueue.WorkloadQuotaReserved)
			g.Expect(cond).NotTo(gomega.BeNil())
			g.Expect(cond.Status).To(gomega.Equal(metav1.ConditionFalse))
			g.Expect(cond.Message).To(gomega.ContainSubstring(gpuMemoryAnnotation))
		}, behavioral.Timeout, behavioral.Interval).Should(gomega.Succeed())
		gomega.Consistently(func(g gomega.Gomega) {
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(wl), createdWorkload)).To(gomega.Succeed())
			g.Expect(createdWorkload.Status.Admission).To(gomega.BeNil())
		}, behavioral.ConsistentDuration, behavioral.ShortInterval).Should(gomega.Succeed())
	})
})
