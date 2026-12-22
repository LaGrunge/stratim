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

//go:build test

package setup

import (
	"io"
	"net"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// Link is the network between an agent and the server, which can be cut.
type Link struct {
	// Addr is where the agent reaches the server through the link.
	Addr string

	mu    sync.Mutex
	cut   bool
	conns map[net.Conn]struct{}
}

// NewLink serves a link to the server at target until the test ends.
func NewLink(t *testing.T, target string) *Link {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	l := &Link{Addr: lis.Addr().String(), conns: make(map[net.Conn]struct{})}
	t.Cleanup(func() {
		lis.Close()
		l.Cut()
	})
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go l.carry(conn, target)
		}
	}()
	return l
}

// carry carries what comes over conn to the target and back, until either
// ends or the link is cut.
func (l *Link) carry(conn net.Conn, target string) {
	defer conn.Close()
	server, err := net.Dial("tcp", target)
	if err != nil {
		return
	}
	defer server.Close()
	l.mu.Lock()
	if l.cut {
		l.mu.Unlock()
		return
	}
	l.conns[conn], l.conns[server] = struct{}{}, struct{}{}
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.conns, conn)
		delete(l.conns, server)
	}()
	ended := make(chan struct{}, 2)
	for from, to := range map[net.Conn]net.Conn{conn: server, server: conn} {
		go func() {
			_, _ = io.Copy(to, from)
			ended <- struct{}{}
		}()
	}
	<-ended
}

// Cut cuts the link: what it carries ends, nothing gets over it.
func (l *Link) Cut() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = true
	for conn := range l.conns {
		conn.Close()
	}
}

// Restore has the link carry again.
func (l *Link) Restore() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = false
}
