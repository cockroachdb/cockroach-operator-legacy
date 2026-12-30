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
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

// artifactDirVar is set by Bazel, which keeps the directory's files under bazel-testlogs.
const artifactDirVar = "TEST_UNDECLARED_OUTPUTS_DIR"

const (
	artifactTimeout        = 3 * time.Minute
	artifactRequestTimeout = 15 * time.Second
	artifactLogLines       = int64(2000)
)

// artifactResources are saved from every namespace. CI artifacts are public, so never add Secrets or ConfigMaps.
var artifactResources = []schema.GroupVersionResource{
	{Version: "v1", Resource: "nodes"},
	{Version: "v1", Resource: "persistentvolumes"},
	{Version: "v1", Resource: "persistentvolumeclaims"},
	{Version: "v1", Resource: "pods"},
	{Version: "v1", Resource: "services"},
	{Version: "v1", Resource: "events"},
	{Group: "apps", Version: "v1", Resource: "statefulsets"},
	{Group: "batch", Version: "v1", Resource: "jobs"},
	{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"},
	{Group: "crdb.cockroachlabs.com", Version: "v1alpha1", Resource: "crdbclusters"},
}

// failureReporter is the part of testing.T that artifact collection needs.
type failureReporter interface {
	Failed() bool
	Logf(format string, args ...interface{})
	Name() string
}

// captureOnFailure returns a function that saves the cluster's state the first time it's called after a failure.
// Errors are only logged, so they can't hide the original failure.
func captureOnFailure(t failureReporter, clientset kubernetes.Interface, dyn dynamic.Interface) func() {
	var once sync.Once
	return func() {
		root := os.Getenv(artifactDirVar)
		if root == "" || !t.Failed() {
			return
		}
		once.Do(func() {
			dir := filepath.Join(root, artifactName(t.Name()))
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Logf("cannot create artifact directory: %v", err)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), artifactTimeout)
			defer cancel()
			c := artifactCollector{t: t, dir: dir, clientset: clientset, dyn: dyn}
			c.saveResources(ctx)
			c.savePodLogs(ctx)
			t.Logf("saved failure artifacts to %s", dir)
		})
	}
}

type artifactCollector struct {
	t         failureReporter
	dir       string
	clientset kubernetes.Interface
	dyn       dynamic.Interface
}

func (c artifactCollector) saveResources(ctx context.Context) {
	for _, gvr := range artifactResources {
		c.save(gvr.Resource+".yaml", func() ([]byte, error) {
			ctx, cancel := context.WithTimeout(ctx, artifactRequestTimeout)
			defer cancel()
			list, err := c.dyn.Resource(gvr).List(ctx, metav1.ListOptions{})
			if err != nil {
				return nil, err
			}
			for i := range list.Items {
				list.Items[i].SetManagedFields(nil)
			}
			return yaml.Marshal(list)
		})
	}
}

func (c artifactCollector) savePodLogs(ctx context.Context) {
	listCtx, cancel := context.WithTimeout(ctx, artifactRequestTimeout)
	defer cancel()
	pods, err := c.clientset.CoreV1().Pods(metav1.NamespaceAll).List(listCtx, metav1.ListOptions{})
	if err != nil {
		c.t.Logf("cannot list pods for their logs: %v", err)
		return
	}

	for _, pod := range pods.Items {
		statuses := append(append([]corev1.ContainerStatus{}, pod.Status.InitContainerStatuses...),
			pod.Status.ContainerStatuses...)
		for _, status := range statuses {
			name := artifactName(fmt.Sprintf("%s_%s_%s", pod.Namespace, pod.Name, status.Name))
			c.saveLog(ctx, name+".log", pod, status.Name, false)
			if status.RestartCount > 0 {
				c.saveLog(ctx, name+"_previous.log", pod, status.Name, true)
			}
		}
	}
}

func (c artifactCollector) saveLog(ctx context.Context, file string, pod corev1.Pod, container string, previous bool) {
	c.save(file, func() ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, artifactRequestTimeout)
		defer cancel()
		lines := artifactLogLines
		stream, err := c.clientset.CoreV1().Pods(pod.Namespace).GetLogs(pod.Name, &corev1.PodLogOptions{
			Container:  container,
			Previous:   previous,
			TailLines:  &lines,
			Timestamps: true,
		}).Stream(ctx)
		if err != nil {
			return nil, err
		}
		defer stream.Close()
		var out bytes.Buffer
		_, err = io.Copy(&out, stream)
		return out.Bytes(), err
	})
}

// save writes what fetch returns to the file, including any error.
func (c artifactCollector) save(file string, fetch func() ([]byte, error)) {
	data, err := fetch()
	if err != nil {
		data = append(data, []byte(fmt.Sprintf("\ncollection error: %v\n", err))...)
	}
	if err := os.WriteFile(filepath.Join(c.dir, file), data, 0644); err != nil {
		c.t.Logf("cannot write artifact %s: %v", file, err)
	}
}

// artifactName replaces characters that upload-artifact rejects in a path, and flattens subtest names.
func artifactName(name string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>| `, r) {
			return '_'
		}
		return r
	}, name)
}
