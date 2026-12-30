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
	"os"
	"path/filepath"
	"testing"

	"github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/kubernetes/scheme"
	clienttesting "k8s.io/client-go/testing"
)

type fakeReporter struct {
	failed bool
}

func (r *fakeReporter) Failed() bool                    { return r.failed }
func (r *fakeReporter) Logf(_ string, _ ...interface{}) {}
func (r *fakeReporter) Name() string                    { return "TestCreate/with a: subtest" }

func fakeClients() (*fake.Clientset, *dynamicfake.FakeDynamicClient) {
	objs := []runtime.Object{
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "crdb-0", Namespace: "crdb-test-abc"},
			Status: corev1.PodStatus{
				InitContainerStatuses: []corev1.ContainerStatus{{Name: "init"}},
				ContainerStatuses:     []corev1.ContainerStatus{{Name: "db", RestartCount: 1}},
			},
		},
	}
	kinds := map[schema.GroupVersionResource]string{
		{Group: "crdb.cockroachlabs.com", Version: "v1alpha1", Resource: "crdbclusters"}: "CrdbClusterList",
	}
	return fake.NewSimpleClientset(objs...),
		dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme.Scheme, kinds, objs...)
}

// saveArtifacts captures a failed test and returns the directory with its artifacts.
func saveArtifacts(t *testing.T, clientset *fake.Clientset, dyn *dynamicfake.FakeDynamicClient) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv(artifactDirVar, root)
	captureOnFailure(&fakeReporter{failed: true}, clientset, dyn)()
	return filepath.Join(root, "TestCreate_with_a__subtest")
}

func TestCaptureOnFailureSavesClusterState(t *testing.T) {
	clientset, dyn := fakeClients()
	dir := saveArtifacts(t, clientset, dyn)

	pods, err := os.ReadFile(filepath.Join(dir, "pods.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(pods), "crdb-0")
	for _, gvr := range artifactResources {
		require.FileExists(t, filepath.Join(dir, gvr.Resource+".yaml"))
	}
	require.FileExists(t, filepath.Join(dir, "crdb-test-abc_crdb-0_init.log"))
	require.NoFileExists(t, filepath.Join(dir, "crdb-test-abc_crdb-0_init_previous.log"))
	require.FileExists(t, filepath.Join(dir, "crdb-test-abc_crdb-0_db.log"))
	require.FileExists(t, filepath.Join(dir, "crdb-test-abc_crdb-0_db_previous.log"))

	// CI artifacts are public.
	for _, action := range append(clientset.Actions(), dyn.Actions()...) {
		require.NotContains(t, []string{"secrets", "configmaps"}, action.GetResource().Resource)
	}
}

func TestCaptureOnFailureKeepsGoingAfterAnError(t *testing.T) {
	clientset, dyn := fakeClients()
	dyn.PrependReactor("list", "nodes", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("nodes unavailable")
	})
	dir := saveArtifacts(t, clientset, dyn)

	nodes, err := os.ReadFile(filepath.Join(dir, "nodes.yaml"))
	require.NoError(t, err)
	require.Contains(t, string(nodes), "nodes unavailable")
	require.FileExists(t, filepath.Join(dir, "pods.yaml"))
}

func TestCaptureOnFailureSavesNothing(t *testing.T) {
	tests := []struct {
		name   string
		failed bool
		dir    string
	}{
		{name: "test passed", dir: t.TempDir()},
		{name: "no artifact directory", failed: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(artifactDirVar, tt.dir)
			clientset, dyn := fakeClients()

			captureOnFailure(&fakeReporter{failed: tt.failed}, clientset, dyn)()

			require.Empty(t, dyn.Actions())
		})
	}
}

// Stop and t.Cleanup both capture, but the cluster is already being deleted the second time.
func TestCaptureOnFailureKeepsTheFirstSnapshot(t *testing.T) {
	t.Setenv(artifactDirVar, t.TempDir())
	clientset, dyn := fakeClients()
	reporter := &fakeReporter{}
	capture := captureOnFailure(reporter, clientset, dyn)

	capture()
	require.Empty(t, dyn.Actions())

	reporter.failed = true
	capture()
	require.Len(t, dyn.Actions(), len(artifactResources))
	capture()
	require.Len(t, dyn.Actions(), len(artifactResources))
}
