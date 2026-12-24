// Copyright 2026 Woodpecker Authors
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

package rpc

import (
	"context"
	"crypto/tls"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	grpc_credentials "google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
)

// reconnectParams has an agent try to reconnect to the server it lost at
// least every reconnectMaxDelay: gRPC's default waits up to two minutes
// between tries, which a server back after a deploy would wait for.
var reconnectParams = grpc.ConnectParams{
	Backoff: backoff.Config{
		BaseDelay:  time.Second,
		Multiplier: backoff.DefaultConfig.Multiplier,
		Jitter:     backoff.DefaultConfig.Jitter,
		MaxDelay:   reconnectMaxDelay,
	},
	MinConnectTimeout: 20 * time.Second, //nolint:mnd
}

const reconnectMaxDelay = 5 * time.Second

// DialConfig bundles everything Dial needs. Callers build this from a
// *cli.Command (production) or with literals (tests).
type DialConfig struct {
	ServerAddr string
	AgentToken string
	AgentID    int64
	// Hostname is the name of its machine every call of the agent tells.
	Hostname         string
	Secure           bool
	SkipTLSVerify    bool
	KeepaliveTime    time.Duration
	KeepaliveTimeout time.Duration
	AuthRefreshEvery time.Duration
	// Capabilities are what the agent tells it is able to, as
	// rpc.CapabilityOutputs.
	Capabilities []string
}

// AgentConn holds the two gRPC connections and the auth interceptor an agent
// needs. Callers are responsible for closing both connections and canceling
// the auth context passed to Dial when the agent shuts down.
type AgentConn struct {
	AuthConn        *grpc.ClientConn
	MainConn        *grpc.ClientConn
	AuthInterceptor *AuthInterceptor
	AgentID         int64
}

// AddCapability tells the server from now on that the agent is able to more. For the
// server to give it work for that, it registers after.
func (c *AgentConn) AddCapability(capability string) {
	c.AuthInterceptor.mu.Lock()
	defer c.AuthInterceptor.mu.Unlock()
	if !slices.Contains(c.AuthInterceptor.capabilities, capability) {
		c.AuthInterceptor.capabilities = append(c.AuthInterceptor.capabilities, capability)
	}
}

// Refused is closed once the server refused the agent for the version of the protocol
// it speaks: it is to end then, with Refusal.
func (c *AgentConn) Refused() <-chan struct{} { return c.AuthInterceptor.refused }

// Refusal is why the server refused the agent, nil while it did not.
func (c *AgentConn) Refusal() error {
	select {
	case <-c.AuthInterceptor.refused:
		return c.AuthInterceptor.refusal
	default:
		return nil
	}
}

// Close closes both connections. Safe to call even if one or both are nil.
func (c *AgentConn) Close() {
	if c.MainConn != nil {
		_ = c.MainConn.Close()
	}
	if c.AuthConn != nil {
		_ = c.AuthConn.Close()
	}
}

// Dial builds the auth gRPC connection, authenticates, then builds the
// authenticated main gRPC connection.
//
// The authCtx parameter governs the lifetime of the token-refresh goroutine
// inside the interceptor; callers typically want a context separate from
// request ctx so the interceptor survives long-running polls.
func Dial(authCtx context.Context, cfg DialConfig) (*AgentConn, error) {
	var transport grpc.DialOption
	if cfg.Secure {
		transport = grpc.WithTransportCredentials(grpc_credentials.NewTLS(
			&tls.Config{InsecureSkipVerify: cfg.SkipTLSVerify}, //nolint:gosec // user-opt-in via DialConfig.SkipTLSVerify
		))
	} else {
		transport = grpc.WithTransportCredentials(insecure.NewCredentials())
	}

	keepaliveOpts := grpc.WithKeepaliveParams(keepalive.ClientParameters{
		Time:    cfg.KeepaliveTime,
		Timeout: cfg.KeepaliveTimeout,
	})
	connectOpts := grpc.WithConnectParams(reconnectParams)

	if after, ok := strings.CutPrefix(cfg.ServerAddr, "unix://"); ok {
		addr, _ := filepath.Abs(after)
		if _, err := os.Stat(addr); err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("can not connect to unix socket, %q not exist", addr)
			}
			return nil, fmt.Errorf("can not get unix socket stat: %w", err)
		}
		cfg.ServerAddr = "unix://" + addr
	}

	dial := func(opts ...grpc.DialOption) (*grpc.ClientConn, error) {
		return grpc.NewClient(cfg.ServerAddr, append(append(tells(cfg.Hostname), transport, keepaliveOpts, connectOpts), opts...)...)
	}
	authConn, err := dial()
	if err != nil {
		return nil, fmt.Errorf("create auth gRPC connection: %w", err)
	}

	authClient := NewAuthGrpcClient(authConn, cfg.AgentToken, cfg.AgentID)
	reportedAgentID := authClient.AgentID()
	authInterceptor, err := NewAuthInterceptor(authCtx, authClient, cfg.AuthRefreshEvery)
	if err != nil {
		_ = authConn.Close()
		return nil, fmt.Errorf("authenticate with server: %w", err)
	}
	authInterceptor.capabilities = cfg.Capabilities

	mainConn, err := dial(
		grpc.WithChainUnaryInterceptor(authInterceptor.Unary()),
		grpc.WithChainStreamInterceptor(authInterceptor.Stream()),
	)
	if err != nil {
		_ = authConn.Close()
		return nil, fmt.Errorf("create main gRPC connection: %w", err)
	}

	return &AgentConn{
		AuthConn:        authConn,
		MainConn:        mainConn,
		AuthInterceptor: authInterceptor,
		AgentID:         reportedAgentID,
	}, nil
}
