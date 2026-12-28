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

package scale

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func drainStatusCSV(isLive, replicas, isDecommissioning string) string {
	return fmt.Sprintf("x,x,x,x,x,x,x,x,x,x,x\nx,x,x,x,x,x,x,x,%s,%s,%s\n", isLive, replicas, isDecommissioning)
}

func TestParseDrainStatus(t *testing.T) {
	tests := []struct {
		name            string
		stdout          string
		wantReplicas    uint64
		wantErrContains string
	}{
		{
			name:         "live decommissioning with replicas",
			stdout:       drainStatusCSV("true", "5", "true"),
			wantReplicas: 5,
		},
		{
			name:         "live decommissioning drained",
			stdout:       drainStatusCSV("true", "0", "true"),
			wantReplicas: 0,
		},
		{
			name:         "offline decommissioning drained",
			stdout:       drainStatusCSV("false", "0", "true"),
			wantReplicas: 0,
		},
		{
			name:            "offline decommissioning with replicas",
			stdout:          drainStatusCSV("false", "2", "true"),
			wantErrContains: "unexpected node status",
		},
		{
			name:            "offline not decommissioning",
			stdout:          drainStatusCSV("false", "0", "false"),
			wantErrContains: "unexpected node status",
		},
		{
			name:            "live not decommissioning",
			stdout:          drainStatusCSV("true", "0", "false"),
			wantErrContains: "unexpected node status",
		},
		{
			name:            "unknown live state with zero replicas",
			stdout:          drainStatusCSV("unknown", "0", "true"),
			wantErrContains: "unexpected node status",
		},
		{
			name:            "invalid replicas",
			stdout:          drainStatusCSV("true", "abc", "true"),
			wantErrContains: "failed to parse replicas number",
		},
		{
			name:            "too few columns",
			stdout:          "x,x,x\nx,x,x\n",
			wantErrContains: "unexpected node status",
		},
		{
			name:            "missing data row",
			stdout:          "header\n",
			wantErrContains: "failed to get node draining status",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			replicas, err := parseDrainStatus(tc.stdout, 4)
			if tc.wantErrContains != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErrContains)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantReplicas, replicas)
		})
	}
}
