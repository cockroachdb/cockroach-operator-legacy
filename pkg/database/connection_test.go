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

package database

import (
	"context"
	"net"
	"testing"

	"github.com/cockroachdb/errors"
	"github.com/stretchr/testify/require"
)

// Pod host names do not resolve outside the cluster, so they must reach the dialer unchanged.
func TestOpenDBPassesHostToDialer(t *testing.T) {
	var addr string
	dial := func(_ context.Context, _, a string) (net.Conn, error) {
		addr = a
		return nil, errors.New("dial failed")
	}

	_, err := dbConfig{
		Host:     "crdb-0.crdb.ns",
		User:     RootSQLUser,
		DialFunc: &dial,
	}.openDB()

	require.ErrorContains(t, err, "dial failed")
	require.Equal(t, "crdb-0.crdb.ns:26257", addr)
}
