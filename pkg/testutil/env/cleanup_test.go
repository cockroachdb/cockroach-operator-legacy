/*
Copyright 2026 The Cockroach Authors

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    https://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package env

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
)

func testNamespace(name string, terminating bool) *corev1.Namespace {
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if terminating {
		ns.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	}
	return ns
}

func testVolume(name, claimNamespace string) *corev1.PersistentVolume {
	return &corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: corev1.PersistentVolumeSpec{
			ClaimRef: &corev1.ObjectReference{Namespace: claimNamespace, Name: "datadir-crdb-0"},
		},
	}
}

func deleteSandboxNamespaces(t *testing.T, clientset *fake.Clientset, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return DeleteSandboxNamespaces(ctx, clientset, 10*time.Millisecond, t.Logf)
}

func TestDeleteSandboxNamespacesDeletesOnlySandboxes(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		testNamespace("crdb-test-new", false), testNamespace("crdb-test-old", true), testNamespace("default", false),
		testVolume("pvc-new", "crdb-test-new"), testVolume("pvc-old", "crdb-test-old"),
		testVolume("pvc-default", "default"),
	)

	// The fake never finishes deleting a terminating namespace, and it has no provisioner to delete volumes.
	err := deleteSandboxNamespaces(t, clientset, 100*time.Millisecond)
	require.ErrorContains(t, err, "namespaces [crdb-test-old] and persistent volumes [pvc-new pvc-old] are not deleted")

	var deleted []string
	for _, action := range clientset.Actions() {
		if del, ok := action.(clienttesting.DeleteAction); ok {
			deleted = append(deleted, del.GetResource().Resource+"/"+del.GetName())
		}
	}
	require.Equal(t, []string{"namespaces/crdb-test-new"}, deleted)
}

func TestDeleteSandboxNamespacesWaitsForVolumes(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		testNamespace("crdb-test-new", false), testVolume("pvc-new", "crdb-test-new"),
		testVolume("pvc-default", "default"), &corev1.PersistentVolume{ObjectMeta: metav1.ObjectMeta{Name: "unbound"}},
	)
	volumes := corev1.SchemeGroupVersion.WithResource("persistentvolumes")
	listed := 0
	clientset.PrependReactor("list", "persistentvolumes", func(clienttesting.Action) (bool, runtime.Object, error) {
		// The provisioner deletes the volume a while after the namespace controller deletes its claim.
		if listed++; listed == 3 {
			require.NoError(t, clientset.Tracker().Delete(volumes, "", "pvc-new"))
		}
		return false, nil, nil
	})

	require.NoError(t, deleteSandboxNamespaces(t, clientset, time.Minute))
	require.Equal(t, 3, listed)

	_, err := clientset.CoreV1().Namespaces().Get(context.Background(), "crdb-test-new", metav1.GetOptions{})
	require.True(t, apierrors.IsNotFound(err), "namespace is not deleted: %v", err)
}
