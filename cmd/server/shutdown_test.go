// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/pipeline/frontend/jsonnet"
	"go.woodpecker-ci.org/woodpecker/v3/server"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	"go.woodpecker-ci.org/woodpecker/v3/shared/token"
)

// TestMain lets the test binary be the child that evaluates jsonnet, as the
// server binary is.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == jsonnet.ChildCommand {
		jsonnet.RunChild()
	}
	os.Exit(m.Run())
}

// storedUser makes the user of a server that is not started yet, and gives the header of
// their requests.
func storedUser(t *testing.T, file string) http.Header {
	t.Helper()
	s, err := datastore.NewEngine(&store.Opts{Driver: "sqlite3", Config: file, XORM: store.XORM{MaxOpenConns: 1, MaxIdleConns: 1}})
	require.NoError(t, err)
	require.NoError(t, s.Migrate(t.Context(), true))
	user := &model.User{ForgeID: model.ForgeOfEnv, ForgeRemoteID: "1", Login: "octocat", Hash: "hash"}
	require.NoError(t, s.CreateUser(user))
	require.NoError(t, s.Close())
	tok := token.New(token.UserToken)
	tok.Set("user-id", strconv.FormatInt(user.ID, 10))
	signed, err := tok.Sign(user.Hash)
	require.NoError(t, err)
	return http.Header{"Authorization": {"Bearer " + signed}}
}

// TestShutdownEndsStreams stops a server that has a stream of events
// open, as a signal does: run returns within the shutdown timeout,
// and the store is closed after the stream ended.
func TestShutdownEndsStreams(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "server.sock")
	grpc, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	grpcAddr := grpc.Addr().String()
	require.NoError(t, grpc.Close())

	config := server.Config
	t.Cleanup(func() { server.Config = config })
	var closedAfterStream atomic.Bool
	storeClosed := make(chan struct{})
	// ended closes once the client has read the stream to its end; the
	// server closes the connection when the handler returned, so by the
	// time the store closes the client sees that end at once.
	ended := make(chan struct{})
	t.Cleanup(func() { closeStore = func(s store.Store) error { return s.Close() } })
	closeStore = func(s store.Store) error {
		select {
		case <-ended:
			closedAfterStream.Store(true)
		case <-time.After(time.Second):
		}
		close(storeClosed)
		return s.Close()
	}

	auth := storedUser(t, filepath.Join(dir, "woodpecker.sqlite"))
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	ran := make(chan error, 1)
	go func() {
		ran <- genApp().Run(ctx, []string{
			"woodpecker-server",
			"--server-host=http://localhost",
			"--server-addr=unix://" + sock,
			"--grpc-addr=" + grpcAddr,
			"--db-datasource=" + filepath.Join(dir, "woodpecker.sqlite"),
			"--blob-store-file-path=" + filepath.Join(dir, "blobs"),
			"--github",
			"--forge-oauth-client=client",
			"--forge-oauth-secret=secret",
			"--agent-secret=secret",
			"--log-level=error",
		})
	}()

	require.Eventually(t, func() bool {
		select {
		case err := <-ran:
			require.NoError(t, err, "run ended before it listened")
			t.Fatal("run ended before it listened")
		default:
		}
		_, err := os.Stat(sock)
		return err == nil
	}, 30*time.Second, 50*time.Millisecond, "the server listens")
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost/api/v2/events", nil)
	require.NoError(t, err)
	req.Header = auth
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	r := bufio.NewReader(resp.Body)
	line, err := r.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, "retry: 3000\n", line, "the stream is open")
	go func() {
		defer close(ended)
		_, _ = io.Copy(io.Discard, r)
	}()

	started := time.Now()
	cancel(nil) // as SIGTERM does
	select {
	case err := <-ran:
		assert.NoError(t, err)
	case <-time.After(shutdownTimeout + 5*time.Second):
		t.Fatal("run did not return")
	}
	assert.Less(t, time.Since(started), shutdownTimeout, "the stream ended on the shutdown, not on its timeout")
	<-ended
	select {
	case <-storeClosed:
	default:
		t.Fatal("the store is not closed")
	}
	assert.True(t, closedAfterStream.Load(), "the store is closed after the stream ended")
}
