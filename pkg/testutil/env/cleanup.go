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
	"fmt"
	"strings"
	"time"

	"github.com/cockroachdb/errors"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

// DeleteSandboxNamespaces deletes the namespaces NewSandbox creates and waits until they and the persistent volumes
// bound in them are gone. Deleting a cluster doesn't delete its dynamically provisioned volumes, so their cloud disks
// are left behind unless this finishes first.
//
// It can take more than 5 minutes: the PVCs are deleted only once their namespace's pods are gone, and the last
// CockroachDB node of a cluster has no quorum to drain with, so it runs until its termination grace period ends.
func DeleteSandboxNamespaces(ctx context.Context, clientset kubernetes.Interface, interval time.Duration,
	logf func(format string, args ...interface{})) error {
	namespaces, err := sandboxNamespaces(ctx, clientset)
	if err != nil {
		return err
	}

	for _, ns := range namespaces {
		if ns.DeletionTimestamp != nil {
			continue
		}
		logf("deleting namespace %s", ns.Name)
		err := clientset.CoreV1().Namespaces().Delete(ctx, ns.Name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return errors.Wrapf(err, "failed to delete namespace %s", ns.Name)
		}
	}

	var left leftovers
	err = wait.PollUntilContextCancel(ctx, interval, true, func(ctx context.Context) (bool, error) {
		current, err := listLeftovers(ctx, clientset)
		if err != nil {
			logf("cannot list what is left: %v", err)
			return false, nil
		}
		left = current
		if left.empty() {
			return true, nil
		}
		logf("waiting for %s to be deleted", left)
		return false, nil
	})
	if err != nil {
		return errors.Wrapf(err, "%s are not deleted", left)
	}
	return nil
}

type leftovers struct {
	namespaces []string
	volumes    []string
}

func (l leftovers) empty() bool {
	return len(l.namespaces) == 0 && len(l.volumes) == 0
}

func (l leftovers) String() string {
	return fmt.Sprintf("namespaces %v and persistent volumes %v", l.namespaces, l.volumes)
}

func listLeftovers(ctx context.Context, clientset kubernetes.Interface) (leftovers, error) {
	namespaces, err := sandboxNamespaces(ctx, clientset)
	if err != nil {
		return leftovers{}, err
	}
	volumes, err := clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return leftovers{}, errors.Wrap(err, "failed to list persistent volumes")
	}

	var left leftovers
	for _, ns := range namespaces {
		left.namespaces = append(left.namespaces, ns.Name)
	}
	for _, pv := range volumes.Items {
		if ref := pv.Spec.ClaimRef; ref != nil && strings.HasPrefix(ref.Namespace, DefaultNsName) {
			left.volumes = append(left.volumes, pv.Name)
		}
	}
	return left, nil
}

func sandboxNamespaces(ctx context.Context, clientset kubernetes.Interface) ([]corev1.Namespace, error) {
	list, err := clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, errors.Wrap(err, "failed to list namespaces")
	}
	var namespaces []corev1.Namespace
	for _, ns := range list.Items {
		if strings.HasPrefix(ns.Name, DefaultNsName) {
			namespaces = append(namespaces, ns)
		}
	}
	return namespaces, nil
}
