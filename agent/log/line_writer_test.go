// Copyright 2019 Woodpecker Authors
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

package log_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"go.woodpecker-ci.org/woodpecker/v3/agent/log"
	"go.woodpecker-ci.org/woodpecker/v3/pipeline/shared"
	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	rpc_mocks "go.woodpecker-ci.org/woodpecker/v3/rpc/mocks"
)

// enqueued records the entries enqueued to peer.
func enqueued(peer *rpc_mocks.MockPeer) *[]*rpc.LogEntry {
	var entries []*rpc.LogEntry
	peer.On("EnqueueLog", mock.Anything).Run(func(args mock.Arguments) {
		entry, _ := args.Get(0).(*rpc.LogEntry)
		entries = append(entries, entry)
	})
	return &entries
}

// untaken checks each entry tells when it was taken, between before and
// after, and clears it to compare the rest.
func untaken(t *testing.T, entries []*rpc.LogEntry, before, after time.Time) []*rpc.LogEntry {
	t.Helper()
	for _, e := range entries {
		assert.GreaterOrEqual(t, e.Taken, before.UnixMilli())
		assert.LessOrEqual(t, e.Taken, after.UnixMilli())
		e.Taken = 0
	}
	return entries
}

func TestLineWriter(t *testing.T) {
	peer := rpc_mocks.NewMockPeer(t)
	entries := enqueued(peer)

	lw := log.NewLineWriter(peer, "e9ea76a5-44a1-4059-9c4a-6956c478b26d", 2)

	before := time.Now()
	_, err := lw.Write([]byte("hello world\n"))
	assert.NoError(t, err)
	_, err = lw.Write([]byte("the previous line had no newline at the end"))
	assert.NoError(t, err)

	assert.Equal(t, []*rpc.LogEntry{{
		StepUUID: "e9ea76a5-44a1-4059-9c4a-6956c478b26d",
		Attempt:  2,
		Time:     0,
		Type:     rpc.LogEntryStdout,
		Line:     0,
		Data:     []byte("hello world"),
	}, {
		StepUUID: "e9ea76a5-44a1-4059-9c4a-6956c478b26d",
		Attempt:  2,
		Time:     0,
		Type:     rpc.LogEntryStdout,
		Line:     1,
		Data:     []byte("the previous line had no newline at the end"),
	}}, untaken(t, *entries, before, time.Now()))
}

// TestLineWriterWithSecretsReplaceWriter guards the agent contract: wrapping the
// line writer in shared.NewSecretsReplaceWriter masks secret values before they
// are enqueued, matching the previous built-in masking behavior.
func TestLineWriterWithSecretsReplaceWriter(t *testing.T) {
	peer := rpc_mocks.NewMockPeer(t)
	entries := enqueued(peer)

	lw := shared.NewSecretsReplaceWriter(
		log.NewLineWriter(peer, "e9ea76a5-44a1-4059-9c4a-6956c478b26d", 2),
		[]string{"world"},
	)

	before := time.Now()
	_, err := lw.Write([]byte("hello world\n"))
	assert.NoError(t, err)

	assert.Equal(t, []*rpc.LogEntry{{
		StepUUID: "e9ea76a5-44a1-4059-9c4a-6956c478b26d",
		Attempt:  2,
		Time:     0,
		Type:     rpc.LogEntryStdout,
		Line:     0,
		Data:     []byte("hello ********"),
	}}, untaken(t, *entries, before, time.Now()))
}

// TestLineWriterDoesNotRetainInput guards the io.Writer contract: the caller
// may reuse its buffer after Write returns, while the entry stays queued.
func TestLineWriterDoesNotRetainInput(t *testing.T) {
	var got *rpc.LogEntry
	peer := rpc_mocks.NewMockPeer(t)
	peer.On("EnqueueLog", mock.Anything).Run(func(args mock.Arguments) {
		got, _ = args.Get(0).(*rpc.LogEntry)
	})

	lw := log.NewLineWriter(peer, "e9ea76a5-44a1-4059-9c4a-6956c478b26d", 2)

	buf := []byte("hello world\n")
	_, err := lw.Write(buf)
	assert.NoError(t, err)
	copy(buf, "XXXXXXXXXXX")

	if assert.NotNil(t, got) {
		assert.Equal(t, "hello world", string(got.Data))
	}
}
