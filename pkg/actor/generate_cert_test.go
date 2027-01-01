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

package actor_test

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"os"
	"testing"

	api "github.com/cockroachdb/cockroach-operator/apis/v1alpha1"
	"github.com/cockroachdb/cockroach-operator/pkg/actor"
	"github.com/cockroachdb/cockroach-operator/pkg/resource"
	"github.com/cockroachdb/cockroach-operator/pkg/testutil"
	"github.com/cockroachdb/cockroach-operator/pkg/testutil/env"
	"github.com/go-logr/zapr"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// TestMain puts the bazel-provided cockroach binary on PATH; certificate
// generation shells out to it (see //hack/bin:cockroach in BUILD.bazel).
// Outside bazel, env.ExpandPath shells out to `bazel info workspace` and
// panics without bazel, the same as pkg/security.
func TestMain(m *testing.M) {
	env.PrependToPath(env.ExpandPath("hack/bin"))
	os.Exit(m.Run())
}

// newCertTestEnv returns a secure one-node cluster with the given ingress
// config (nil for none) stored in a fake API server, and the certificate actor
// bound to that server. The
// controller-runtime fake is used directly, with the status subresource
// registered, because Act writes annotations with Update and conditions with
// Status().Update and the test must observe both.
func newCertTestEnv(
	t *testing.T, ingress *api.IngressConfig,
) (*resource.Cluster, client.Client, actor.Actor) {
	t.Helper()
	scheme := testutil.InitScheme(t)
	cluster := testutil.NewBuilder("cockroachdb").
		Namespaced("default").
		WithUID("cockroachdb-uid").
		WithNodeCount(1).
		WithTLS().
		WithIngress(ingress).
		Cluster()
	cl := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&api.CrdbCluster{}).
		WithObjects(cluster.Unwrap()).
		Build()
	return cluster, cl, actor.NewGenerateCert(cl)
}

// refetchCluster re-reads the CrdbCluster so assertions and the next Act see
// what was persisted, not what the previous wrapper held.
func refetchCluster(t *testing.T, cl client.Client, cluster *resource.Cluster) *resource.Cluster {
	t.Helper()
	cr := &api.CrdbCluster{}
	key := types.NamespacedName{Namespace: cluster.Namespace(), Name: cluster.Name()}
	require.NoError(t, cl.Get(context.Background(), key, cr))
	c := resource.NewCluster(cr)
	return &c
}

// nodeCertPEM returns the PEM-encoded node certificate stored in the node TLS
// secret; comparing PEM bytes across Act calls detects regeneration.
func nodeCertPEM(t *testing.T, cl client.Client, cluster *resource.Cluster) []byte {
	t.Helper()
	secret := &corev1.Secret{}
	key := types.NamespacedName{Namespace: cluster.Namespace(), Name: cluster.NodeTLSSecretName()}
	require.NoError(t, cl.Get(context.Background(), key, secret))
	return secret.Data[corev1.TLSCertKey]
}

// dnsNames parses a PEM certificate and returns its SAN DNS names.
func dnsNames(t *testing.T, pemCert []byte) []string {
	t.Helper()
	block, _ := pem.Decode(pemCert)
	require.NotNil(t, block, "node secret must hold a PEM certificate")
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert.DNSNames
}

// TestGenerateCertRequestsRestartWhenLiveCertChanges walks the certificate
// actor through a cluster's life: first generation, then a change that
// regenerates a certificate the pods already hold.
//
// Regenerating a certificate the pods already hold must request a rolling
// restart, whatever the reason for regenerating: pods copy certificates into
// an emptyDir at init and never re-read them. Before this was derived from
// the regeneration itself, adding the first SQL ingress host regenerated the
// certificate without a restart, because the decision keyed on the
// SQL-ingress condition the ingress actor sets only later.
func TestGenerateCertRequestsRestartWhenLiveCertChanges(t *testing.T) {
	ctx := context.Background()
	log := zapr.NewLogger(zaptest.NewLogger(t))
	cluster, cl, act := newCertTestEnv(t, nil /* ingress */)

	// First generation: no pods exist yet, so no restart is requested.
	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)
	require.True(t, cluster.True(api.CertificateGenerated))
	require.Empty(t, cluster.GetAnnotationRestartType(), "first generation must not request a restart")
	firstCert := nodeCertPEM(t, cl, cluster)

	// Expose SQL ingress for the first time. The ingress actor has not run
	// yet, so the SQL-ingress condition is still false.
	cr := cluster.Unwrap()
	cr.Spec.Ingress = &api.IngressConfig{SQL: &api.Ingress{Host: "sql.example.com"}}
	require.NoError(t, cl.Update(ctx, cr))
	cluster = refetchCluster(t, cl, cluster)

	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)
	secondCert := nodeCertPEM(t, cl, cluster)
	require.Contains(t, dnsNames(t, secondCert), "sql.example.com", "node cert must be regenerated with the new host")
	require.NotEqual(t, firstCert, secondCert)
	require.Equal(t, "sql.example.com", cluster.Status().SQLHost)

	// The live certificate changed, so the pods must be rolled.
	require.Equal(t, api.ClusterRestartType(api.RollingRestart).String(), cluster.GetAnnotationRestartType())

	// A run that changes nothing must not request a restart. Clear the
	// annotation the way the restart actor would.
	cluster.DeleteRestartTypeAnnotation()
	require.NoError(t, cl.Update(ctx, cluster.Unwrap()))
	cluster = refetchCluster(t, cl, cluster)

	// The ingress actor has run by now in production; with the condition
	// true, a restart decision that still consulted it would re-request a
	// restart here.
	cluster.SetTrue(api.CrdbSQLIngressExposedCondition)
	require.NoError(t, cl.Status().Update(ctx, cluster.Unwrap()))
	cluster = refetchCluster(t, cl, cluster)

	// In production the director would not dispatch the actor here; this
	// pins the actor's own contract.
	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)
	thirdCert := nodeCertPEM(t, cl, cluster)
	require.Equal(t, secondCert, thirdCert, "an unchanged host must not regenerate the certificate")
	require.Empty(t, cluster.GetAnnotationRestartType(), "no regeneration, no restart")

	// A host change on an already-exposed cluster is the case the old code
	// handled; it must keep working now that the condition is no longer
	// consulted.
	cr = cluster.Unwrap()
	cr.Spec.Ingress.SQL.Host = "sql2.example.com"
	require.NoError(t, cl.Update(ctx, cr))
	cluster = refetchCluster(t, cl, cluster)
	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)
	fourthCert := nodeCertPEM(t, cl, cluster)
	require.Contains(t, dnsNames(t, fourthCert), "sql2.example.com", "node cert must be regenerated with the new host")
	require.NotEqual(t, thirdCert, fourthCert)
	require.Equal(t, "sql2.example.com", cluster.Status().SQLHost)
	require.Equal(t, api.ClusterRestartType(api.RollingRestart).String(), cluster.GetAnnotationRestartType())
}

// TestGenerateCertFirstGenerationWithIngressHostRequestsNoRestart generates
// the first certificates for a cluster whose spec already names a SQL ingress
// host, so the host change and the first generation happen in the same run.
func TestGenerateCertFirstGenerationWithIngressHostRequestsNoRestart(t *testing.T) {
	ctx := context.Background()
	log := zapr.NewLogger(zaptest.NewLogger(t))
	const host = "sql.example.com"
	cluster, cl, act := newCertTestEnv(t, &api.IngressConfig{SQL: &api.Ingress{Host: host}})

	// The secret was not ready before this run, so nothing holds the old
	// certificate; this pins that replacedLiveCert reads the secret's state
	// before the write, not after.
	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)
	require.Contains(t, dnsNames(t, nodeCertPEM(t, cl, cluster)), host)
	require.True(t, cluster.True(api.CertificateGenerated))
	require.Equal(t, host, cluster.Status().SQLHost)
	require.Empty(t, cluster.GetAnnotationRestartType(), "first generation must not request a restart")
}

func parseCert(t *testing.T, pemBytes []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(pemBytes)
	require.NotNil(t, block, "expected PEM-encoded certificate")
	cert, err := x509.ParseCertificate(block.Bytes)
	require.NoError(t, err)
	return cert
}

func verifySignedByCA(t *testing.T, leafPEM, caPEM []byte) {
	t.Helper()
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caPEM), "must parse CA certificate PEM")
	leaf := parseCert(t, leafPEM)
	_, err := leaf.Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	require.NoError(t, err, "leaf certificate must be signed by the cluster CA")
}

// TestGenerateCertRegeneratesMissingLeafSecretsWithExistingCA verifies that
// generateCA persists both ca.key and ca.crt in the CA secret and restores both
// into CertsDir on subsequent runs, so regenerating a missing node or client
// secret does not fail or panic with "ca.crt: no such file or directory".
func TestGenerateCertRegeneratesMissingLeafSecretsWithExistingCA(t *testing.T) {
	ctx := context.Background()
	log := zapr.NewLogger(zaptest.NewLogger(t))
	cluster, cl, act := newCertTestEnv(t, nil /* ingress */)

	require.NoError(t, act.Act(ctx, cluster, log))
	cluster = refetchCluster(t, cl, cluster)

	caSecret := &corev1.Secret{}
	require.NoError(t, cl.Get(ctx, types.NamespacedName{
		Namespace: cluster.Namespace(),
		Name:      cluster.CASecretName(),
	}, caSecret))
	require.NotEmpty(t, caSecret.Data["ca.key"], "CA secret must store ca.key")
	require.NotEmpty(t, caSecret.Data["ca.crt"], "CA secret must store ca.crt")
	origCAKey := append([]byte(nil), caSecret.Data["ca.key"]...)
	origCACrt := append([]byte(nil), caSecret.Data["ca.crt"]...)

	// Simulate interrupted initial reconciliation or manual rotation where
	// both leaf secrets are absent while the CA secret already exists.
	for _, secretName := range []string{cluster.NodeTLSSecretName(), cluster.ClientTLSSecretName()} {
		s := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace(), Name: secretName}, s))
		require.NoError(t, cl.Delete(ctx, s))
	}

	require.NotPanics(t, func() {
		require.NoError(t, act.Act(ctx, cluster, log))
	})

	// CA identity must remain unchanged and both regenerated leaf certs must
	// chain back to the original CA certificate.
	require.NoError(t, cl.Get(ctx, types.NamespacedName{
		Namespace: cluster.Namespace(),
		Name:      cluster.CASecretName(),
	}, caSecret))
	require.Equal(t, origCAKey, caSecret.Data["ca.key"])
	require.Equal(t, origCACrt, caSecret.Data["ca.crt"])

	for _, secretName := range []string{cluster.NodeTLSSecretName(), cluster.ClientTLSSecretName()} {
		leafSecret := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace(), Name: secretName}, leafSecret))
		require.Equal(t, origCACrt, leafSecret.Data["ca.crt"])
		verifySignedByCA(t, leafSecret.Data[corev1.TLSCertKey], origCACrt)
	}
}

// TestGenerateCertBackfillsLegacyKeyOnlyCASecret verifies upgrade compatibility
// for clusters created by older operator versions where the CA secret stored
// only ca.key without ca.crt.
func TestGenerateCertBackfillsLegacyKeyOnlyCASecret(t *testing.T) {
	ctx := context.Background()
	log := zapr.NewLogger(zaptest.NewLogger(t))

	t.Run("recovers ca.crt from existing leaf secret without rotating CA", func(t *testing.T) {
		cluster, cl, act := newCertTestEnv(t, nil)
		require.NoError(t, act.Act(ctx, cluster, log))
		cluster = refetchCluster(t, cl, cluster)

		nodeSecret := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.NodeTLSSecretName(),
		}, nodeSecret))
		origCACrt := append([]byte(nil), nodeSecret.Data["ca.crt"]...)

		// Strip ca.crt from the CA secret to simulate a pre-fix cluster, and
		// delete the client secret so generateClientCert must run.
		caSecret := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.CASecretName(),
		}, caSecret))
		origCAKey := append([]byte(nil), caSecret.Data["ca.key"]...)
		delete(caSecret.Data, "ca.crt")
		require.NoError(t, cl.Update(ctx, caSecret))

		clientSecret := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.ClientTLSSecretName(),
		}, clientSecret))
		require.NoError(t, cl.Delete(ctx, clientSecret))

		require.NotPanics(t, func() {
			require.NoError(t, act.Act(ctx, cluster, log))
		})

		// CA secret must now have the recovered ca.crt without rotating ca.key,
		// and the regenerated client cert must verify against origCACrt.
		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.CASecretName(),
		}, caSecret))
		require.Equal(t, origCAKey, caSecret.Data["ca.key"])
		require.Equal(t, origCACrt, caSecret.Data["ca.crt"])

		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.ClientTLSSecretName(),
		}, clientSecret))
		verifySignedByCA(t, clientSecret.Data[corev1.TLSCertKey], origCACrt)
	})

	t.Run("regenerates full CA when legacy key-only CA secret has no leaf secrets", func(t *testing.T) {
		cluster, cl, act := newCertTestEnv(t, nil)
		require.NoError(t, act.Act(ctx, cluster, log))
		cluster = refetchCluster(t, cl, cluster)

		// Leave only ca.key in the CA secret and delete both leaf secrets
		// (simulating an interrupted initial reconciliation under old code).
		caSecret := &corev1.Secret{}
		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.CASecretName(),
		}, caSecret))
		delete(caSecret.Data, "ca.crt")
		require.NoError(t, cl.Update(ctx, caSecret))

		for _, secretName := range []string{cluster.NodeTLSSecretName(), cluster.ClientTLSSecretName()} {
			s := &corev1.Secret{}
			require.NoError(t, cl.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace(), Name: secretName}, s))
			require.NoError(t, cl.Delete(ctx, s))
		}

		require.NotPanics(t, func() {
			require.NoError(t, act.Act(ctx, cluster, log))
		})

		require.NoError(t, cl.Get(ctx, types.NamespacedName{
			Namespace: cluster.Namespace(),
			Name:      cluster.CASecretName(),
		}, caSecret))
		require.NotEmpty(t, caSecret.Data["ca.key"])
		require.NotEmpty(t, caSecret.Data["ca.crt"])

		for _, secretName := range []string{cluster.NodeTLSSecretName(), cluster.ClientTLSSecretName()} {
			leafSecret := &corev1.Secret{}
			require.NoError(t, cl.Get(ctx, types.NamespacedName{Namespace: cluster.Namespace(), Name: secretName}, leafSecret))
			verifySignedByCA(t, leafSecret.Data[corev1.TLSCertKey], caSecret.Data["ca.crt"])
		}
	})
}
