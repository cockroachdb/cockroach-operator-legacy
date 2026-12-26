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

package upgradessha256

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cockroachdb/cockroach-operator/e2e"
	"github.com/cockroachdb/cockroach-operator/pkg/controller"
	"github.com/cockroachdb/cockroach-operator/pkg/testutil"
	testenv "github.com/cockroachdb/cockroach-operator/pkg/testutil/env"
	"github.com/go-logr/zapr"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zaptest"
)

// TestUpgradesMinorVersion tests a minor version bump
func TestUpgradesMinorVersion(t *testing.T) {

	// We are testing a Minor Version Upgrade with
	// partition update
	// Going from v26.2.10 to v26.2.11

	if testing.Short() {
		t.Skip("skipping test in short mode.")
	}

	testLog := zapr.NewLogger(zaptest.NewLogger(t))

	e := testenv.CreateActiveEnvForTest()
	env := e.Start()
	defer e.Stop()

	sb := testenv.NewDiffingSandbox(t, env)
	sb.StartManager(t, controller.InitClusterReconcilerWithLogger(testLog))
	// Related images must be in sha256 format.
	t.Setenv("RELATED_IMAGE_COCKROACH_v26_2_10", "cockroachdb/cockroach@sha256:40dea5b4b6e055e648889f4d29887041de026e2573c308ab7d304c103c959c85")
	t.Setenv("RELATED_IMAGE_COCKROACH_v26_2_11", "cockroachdb/cockroach@sha256:811e5001de2f003ca4539b03853d98e1fd79f70bf929393b17a645673f8d5f47")

	builder := testutil.NewBuilder("crdb").WithNodeCount(3).WithTLS().
		WithCockroachDBVersion("v26.2.10").
		WithPVDataStore("1Gi")

	steps := testutil.Steps{
		{
			Name: "creates a 3-nodes secure cluster",
			Test: func(t *testing.T) {
				require.NoError(t, sb.Create(builder.Cr()))
				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
			},
		},
		{
			Name: "upgrades the cluster to the next patch version",
			Test: func(t *testing.T) {
				current := builder.Cr()
				require.NoError(t, sb.Get(current))

				updated := current.DeepCopy()
				updated.Spec.CockroachDBVersion = "v26.2.11"
				require.NoError(t, sb.Patch(updated, client.MergeFrom(current)))

				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
				testutil.RequireDbContainersToUseImage(t, sb, updated)
				t.Log("Done with upgrade")
			},
		},
	}

	steps.Run(t)
}

// TestUpgradesMajorVersion25_2To25_4 upgrades between regular releases, skipping an innovation release
func TestUpgradesMajorVersion25_2To25_4(t *testing.T) {

	// We are testing a Major Version Upgrade with
	// partition update
	// Going from v25.2.28 to v25.4.20 using related images in sha256 image format
	// and cockroachDBVersion field.

	if testing.Short() {
		t.Skip("skipping test in short mode.")
	}

	testLog := zapr.NewLogger(zaptest.NewLogger(t))

	e := testenv.CreateActiveEnvForTest()
	env := e.Start()
	defer e.Stop()

	sb := testenv.NewDiffingSandbox(t, env)
	sb.StartManager(t, controller.InitClusterReconcilerWithLogger(testLog))
	// Related images must be in sha256 format.
	t.Setenv("RELATED_IMAGE_COCKROACH_v25_2_28", "cockroachdb/cockroach@sha256:a2b8b7dd98c04bde5e964b963fa8f1faea01f253e061a68300d389689e0d6ad0")
	t.Setenv("RELATED_IMAGE_COCKROACH_v25_4_20", "cockroachdb/cockroach@sha256:d2504ac78282b77fc739055a5a614b4f47c1f6caa9bf57305a6d00f862084047")
	builder := testutil.NewBuilder("crdb").WithNodeCount(3).WithTLS().
		WithCockroachDBVersion("v25.2.28").
		WithPVDataStore("1Gi")

	steps := testutil.Steps{
		{
			Name: "creates a 3-nodes secure cluster",
			Test: func(t *testing.T) {
				require.NoError(t, sb.Create(builder.Cr()))
				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
			},
		},
		{
			Name: "upgrades the cluster to the next major version using related image in sha256 format",
			Test: func(t *testing.T) {
				current := builder.Cr()
				require.NoError(t, sb.Get(current))

				updated := current.DeepCopy()
				updated.Spec.CockroachDBVersion = "v25.4.20"
				require.NoError(t, sb.Patch(updated, client.MergeFrom(current)))

				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
				testutil.RequireDbContainersToUseImage(t, sb, updated)
				t.Log("Done with upgrade")
			},
		},
	}

	steps.Run(t)
}

// TestUpgradesMajorVersion26_3To26_4 is another major version upgrade
func TestUpgradesMajorVersion26_3To26_4(t *testing.T) {

	if testing.Short() {
		t.Skip("skipping test in short mode.")
	}

	testLog := zapr.NewLogger(zaptest.NewLogger(t))

	e := testenv.CreateActiveEnvForTest()
	env := e.Start()
	defer e.Stop()

	sb := testenv.NewDiffingSandbox(t, env)
	sb.StartManager(t, controller.InitClusterReconcilerWithLogger(testLog))
	// Related images must be in sha256 format.
	t.Setenv("RELATED_IMAGE_COCKROACH_v26_3_5", "cockroachdb/cockroach@sha256:9f9172a9c03771263bd8af89dbb76d490d5cd6d8c6029a23de5b3456f01cb9ff")
	t.Setenv("RELATED_IMAGE_COCKROACH_v26_4_0", "cockroachdb/cockroach@sha256:45c5caf2720d640cb36c0b7d42b7ca3cb435af85e3903c12e3d35659a2a04c67")

	builder := testutil.NewBuilder("crdb").WithNodeCount(3).WithTLS().
		WithCockroachDBVersion("v26.3.5").
		WithPVDataStore("1Gi")

	steps := testutil.Steps{
		{
			Name: "creates a 3-node secure cluster",
			Test: func(t *testing.T) {
				require.NoError(t, sb.Create(builder.Cr()))

				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
			},
		},
		{
			Name: "upgrades the cluster to the next major version",
			Test: func(t *testing.T) {
				current := builder.Cr()
				require.NoError(t, sb.Get(current))

				updated := current.DeepCopy()
				updated.Spec.CockroachDBVersion = "v26.4.0"
				require.NoError(t, sb.Patch(updated, client.MergeFrom(current)))

				testutil.RequireClusterToBeReadyEventuallyTimeout(t, sb, builder, e2e.CreateClusterTimeout)
				testutil.RequireDbContainersToUseImage(t, sb, updated)
				t.Log("Done with major upgrade")
			},
		},
	}

	steps.Run(t)
}
