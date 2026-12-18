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
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/require"
)

// fakePodExecutor records every command and answers `cockroach node status`
// with canned CSV output.
type fakePodExecutor struct {
	t        *testing.T
	nodeHost string
	cmds     [][]string
}

func (f *fakePodExecutor) Exec(_ context.Context, _ uint, cmd []string) (string, string, error) {
	f.cmds = append(f.cmds, cmd)
	joined := strings.Join(cmd, " ")
	switch {
	case strings.HasPrefix(joined, "./cockroach node status") && strings.Contains(joined, "--decommission"):
		return "id,address,sql_address,build,started_at,updated_at,locality,is_available,is_live,gossiped_replicas,is_decommissioning,membership,is_draining\n" +
			"3," + f.nodeHost + ":26258,,v23.1.0,,,,true,true,0,true,decommissioning,true\n", "", nil
	case strings.HasPrefix(joined, "./cockroach node status"):
		return "id,address,sql_address,build,started_at,updated_at,locality,is_available,is_live\n" +
			"1,crdb-0.crdb.default.svc.cluster.local:26258,,v23.1.0,,,,true,true\n" +
			"3," + f.nodeHost + ":26258,,v23.1.0,,,,true,true\n", "", nil
	case strings.HasPrefix(joined, "./cockroach node decommission"):
		return "", "", nil
	}
	f.t.Fatalf("unexpected command: %q", joined)
	return "", "", nil
}

func TestDecommissionPassesPortToEveryCommand(t *testing.T) {
	for _, secure := range []bool{false, true} {
		t.Run(fmt.Sprintf("secure=%t", secure), func(t *testing.T) {
			const port = int32(26258)
			fake := &fakePodExecutor{t: t, nodeHost: "crdb-2.crdb.default.svc.cluster.local"}
			d := &CockroachNodeDrainer{
				Secure:                 secure,
				Logger:                 logr.Discard(),
				Executor:               &CockroachExecutor{Namespace: "default", StatefulSet: "crdb"},
				RangeRelocationTimeout: time.Minute,
				execOverride:           fake,
			}

			require.NoError(t, d.Decommission(context.Background(), 2, port))

			// node status (find id), decommission --wait=none, node status
			// --decommission (twice), decommission (mark decommissioned).
			require.Len(t, fake.cmds, 5)
			for _, cmd := range fake.cmds {
				require.Contains(t, cmd, fmt.Sprintf("--port=%d", port), "command %q", strings.Join(cmd, " "))
			}
			require.Contains(t, fake.cmds[4], "3")
			require.NotContains(t, fake.cmds[4], "--wait=none")
		})
	}
}
