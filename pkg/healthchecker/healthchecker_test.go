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

package healthchecker

import (
	"testing"

	"github.com/cockroachdb/cockroach-operator/pkg/testutil"
	"github.com/stretchr/testify/require"
)

func TestStatusVarsURLFollowsTLSSetting(t *testing.T) {
	tests := []struct {
		name    string
		builder testutil.ClusterBuilder
		want    string
	}{
		{
			name:    "insecure cluster uses http",
			builder: testutil.NewBuilder("crdb").Namespaced("db"),
			want:    "http://crdb-1.crdb.db:8080/_status/vars",
		},
		{
			name:    "secure cluster uses https",
			builder: testutil.NewBuilder("crdb").Namespaced("db").WithTLS(),
			want:    "https://crdb-1.crdb.db:8080/_status/vars",
		},
		{
			name:    "custom http port is kept",
			builder: testutil.NewBuilder("crdb").Namespaced("db").WithHTTPPort(9090),
			want:    "http://crdb-1.crdb.db:9090/_status/vars",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hc := NewHealthChecker(tt.builder.Cluster(), nil, nil)
			require.Equal(t, tt.want, hc.statusVarsURL("crdb-1", "crdb", "db"))
		})
	}
}
