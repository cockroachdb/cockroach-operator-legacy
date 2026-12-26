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

package deployer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// kubetest2 runs Down after Up returns an error, but not if Up exits the process.
func TestDownAfterFailedUp(t *testing.T) {
	tests := []struct {
		name     string
		existing bool
		calls    string
	}{
		{name: "destroys a cluster that failed to install", calls: "create\ndestroy\n"},
		{name: "keeps a cluster that already existed", existing: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			oldHome := home
			home = dir
			t.Cleanup(func() { home = oldHome })

			// Like the real openshift-install, this writes metadata.json before it fails.
			calls := filepath.Join(dir, "calls")
			script := "#!/bin/sh\necho \"$1\" >> '" + calls + "'\n" +
				"if [ \"$1\" = create ]; then echo '{}' > \"$4/metadata.json\"; exit 1; fi\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "openshift-install"), []byte(script), 0755))
			require.NoError(t, os.WriteFile(calls, nil, 0644))
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

			secret := filepath.Join(dir, "secret.json")
			require.NoError(t, os.WriteFile(secret, []byte("{}"), 0600))

			d := &deployer{
				ClusterName:         "test",
				GCPProjectId:        "project",
				GCPRegion:           "us-east1",
				BaseDomain:          "example.com",
				PullSecret:          secret,
				ServiceAccountToken: secret,
				DoNotEnableServices: true,
				DoNotDeleteSA:       true,
			}
			if tt.existing {
				require.NoError(t, os.Mkdir(d.getBaseDir(), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(d.getBaseDir(), "metadata.json"), []byte("{}"), 0644))
			}

			require.Error(t, d.Up())
			require.NoError(t, d.Down())

			got, err := os.ReadFile(calls)
			require.NoError(t, err)
			require.Equal(t, tt.calls, string(got))
			require.Equal(t, tt.existing, fileExists(filepath.Join(d.getBaseDir(), "metadata.json")))
		})
	}
}

// A directory left behind by a failed Up would block every later run with the same name.
func TestDownWhenNothingWasInstalled(t *testing.T) {
	dir := t.TempDir()
	oldHome := home
	home = dir
	t.Cleanup(func() { home = oldHome })

	// This openshift-install fails before it writes metadata.json.
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$1\" >> '" + calls + "'\nexit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "openshift-install"), []byte(script), 0755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	secret := filepath.Join(dir, "secret.json")
	require.NoError(t, os.WriteFile(secret, []byte("{}"), 0600))

	d := &deployer{
		ClusterName:         "test",
		GCPProjectId:        "project",
		GCPRegion:           "us-east1",
		BaseDomain:          "example.com",
		PullSecret:          secret,
		ServiceAccountToken: secret,
		DoNotEnableServices: true,
		DoNotDeleteSA:       true,
	}

	require.Error(t, d.Up())
	require.NoError(t, d.Down())
	require.NoDirExists(t, d.getBaseDir())

	got, err := os.ReadFile(calls)
	require.NoError(t, err)
	require.Equal(t, "create\n", string(got))

	// Without a directory there is no cluster to delete, such as with a mistyped name.
	require.Error(t, d.Down())
}
