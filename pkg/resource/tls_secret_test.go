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

package resource_test

import (
	"context"
	"testing"

	"github.com/cockroachdb/cockroach-operator/pkg/kube"
	"github.com/cockroachdb/cockroach-operator/pkg/resource"
	"github.com/cockroachdb/cockroach-operator/pkg/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestLoadTLSSecret(t *testing.T) {
	ctx := context.TODO()
	scheme := testutil.InitScheme(t)
	fakeClient := testutil.NewFakeClient(scheme)
	r := resource.NewKubeResource(ctx, fakeClient, "test-namespace", kube.DefaultPersister)

	_, err := resource.LoadTLSSecret("non-existing", r)
	assert.True(t, apierrors.IsNotFound(err))
}

func TestTLSSecretReady(t *testing.T) {
	ctx := context.TODO()
	scheme := testutil.InitScheme(t)
	name := "test-secret"
	namespace := "test-namespace"

	tests := []struct {
		name     string
		secret   runtime.Object
		expected bool
	}{
		{
			name: "secret missing required fields",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: namespace,
				},
				Data: map[string][]byte{
					"someKey": {},
				},
			},
			expected: false,
		},
		{
			name: "secret has all required fields",
			secret: &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: namespace,
				},
				Data: map[string][]byte{
					"ca.crt":  {},
					"tls.crt": {},
					"tls.key": {},
				},
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeClient := testutil.NewFakeClient(scheme, tt.secret)
			r := resource.NewKubeResource(ctx, fakeClient, namespace, kube.DefaultPersister)

			actual, err := resource.LoadTLSSecret(name, r)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, actual.Ready())

		})
	}
}

func TestTLSSecretReadyCA(t *testing.T) {
	ctx := context.TODO()
	scheme := testutil.InitScheme(t)
	name := "test-ca-secret"
	namespace := "test-namespace"

	tests := []struct {
		name     string
		data     map[string][]byte
		expected bool
	}{
		{
			name:     "empty secret",
			data:     map[string][]byte{},
			expected: false,
		},
		{
			name: "missing ca.crt",
			data: map[string][]byte{
				"ca.key": []byte("key-pem"),
			},
			expected: false,
		},
		{
			name: "missing ca.key",
			data: map[string][]byte{
				"ca.crt": []byte("cert-pem"),
			},
			expected: false,
		},
		{
			name: "empty ca.crt bytes",
			data: map[string][]byte{
				"ca.key": []byte("key-pem"),
				"ca.crt": {},
			},
			expected: false,
		},
		{
			name: "both ca.key and ca.crt present",
			data: map[string][]byte{
				"ca.key": []byte("key-pem"),
				"ca.crt": []byte("cert-pem"),
			},
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name:      name,
					Namespace: namespace,
				},
				Data: tt.data,
			}
			fakeClient := testutil.NewFakeClient(scheme, secret)
			r := resource.NewKubeResource(ctx, fakeClient, namespace, kube.DefaultPersister)

			actual, err := resource.LoadTLSSecret(name, r)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, actual.ReadyCA())
		})
	}
}
