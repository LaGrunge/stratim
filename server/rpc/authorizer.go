// Copyright 2023 Woodpecker Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package grpc provides gRPC server implementation with JWT-based authentication.
//
// # Authentication Flow
//
// Uses a two-token approach:
//
//  1. Agent Token (long-lived): Configured via WOODPECKER_AGENT_SECRET, used only for initial Auth() call
//  2. JWT Access Token (short-lived, 1 hour): Obtained from Auth(), included in metadata["token"] for all service calls
//
// # Interceptor Architecture
//
// Authorizer interceptors validate JWT tokens on every request:
//  1. Extract JWT from metadata["token"]
//  2. Verify signature and expiration
//  3. Extract agent_id from JWT claims and store in context
//
// Auth endpoint (/proto.WoodpeckerAuth/Auth) bypasses validation to allow initial authentication.
//
// Every call, that one too, is refused unless its metadata has the version of the
// protocol the server speaks, see proto.AgentVersionStatus.
//
// # Usage
//
//	// Server setup
//	jwtManager := NewJWTManager(c.String("grpc-secret"))
//	authorizer := NewAuthorizer(jwtManager)
//	grpcServer := grpc.NewServer(
//	    grpc.StreamInterceptor(authorizer.StreamInterceptor),
//	    grpc.UnaryInterceptor(authorizer.UnaryInterceptor),
//	)
//
//	// Client usage
//	resp, _ := authClient.Auth(ctx, &proto.AuthRequest{AgentToken: "secret", AgentId: -1})
//	ctx = metadata.AppendToOutgoingContext(ctx, "token", resp.AccessToken, proto.VersionHeader, version)
//	workflow, _ := woodpeckerClient.Next(ctx, &proto.NextRequest{...})
package rpc

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc"
	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
)

// StreamContextWrapper wraps gRPC ServerStream to allow context modification.
type StreamContextWrapper interface {
	grpc.ServerStream
	SetContext(context.Context)
}

type wrapper struct {
	grpc.ServerStream
	ctx context.Context
}

func (w *wrapper) Context() context.Context {
	return w.ctx
}

func (w *wrapper) SetContext(ctx context.Context) {
	w.ctx = ctx
}

func newStreamContextWrapper(inner grpc.ServerStream) StreamContextWrapper {
	ctx := inner.Context()
	return &wrapper{
		inner,
		ctx,
	}
}

// Authorizer validates JWT tokens and enriches context with agent information.
type Authorizer struct {
	jwtManager *JWTManager
	refused    refusals
}

// NewAuthorizer creates a new JWT authorizer.
func NewAuthorizer(jwtManager *JWTManager) *Authorizer {
	return &Authorizer{jwtManager: jwtManager}
}

// StreamInterceptor validates JWT tokens for streaming gRPC calls.
func (a *Authorizer) StreamInterceptor(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	_stream := newStreamContextWrapper(stream)

	newCtx, err := a.authorize(stream.Context(), info.FullMethod)
	if err != nil {
		return err
	}

	_stream.SetContext(newCtx)

	return handler(srv, _stream)
}

// UnaryInterceptor validates JWT tokens for unary gRPC calls.
func (a *Authorizer) UnaryInterceptor(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	newCtx, err := a.authorize(ctx, info.FullMethod)
	if err != nil {
		return nil, err
	}
	return handler(newCtx, req)
}

// authorize validates JWT and injects verified agent_id into the context.
// Bypasses the validation, not the check of the version, for the
// /proto.WoodpeckerAuth/Auth endpoint.
func (a *Authorizer) authorize(ctx context.Context, fullMethod string) (context.Context, error) {
	md, ok := metadata.FromIncomingContext(ctx)

	// bypass auth for token endpoint
	if fullMethod == proto.WoodpeckerAuth_Auth_FullMethodName {
		return ctx, a.checkVersion(ctx, md, 0)
	}

	if !ok {
		return ctx, status.Errorf(codes.Unauthenticated, "metadata is not provided")
	}

	values := md["token"]
	if len(values) == 0 {
		return ctx, status.Errorf(codes.Unauthenticated, "token is not provided")
	}

	accessToken := values[0]
	claims, err := a.jwtManager.Verify(accessToken)
	if err != nil {
		return ctx, status.Errorf(codes.Unauthenticated, "access token is invalid: %v", err)
	}

	if err := a.checkVersion(ctx, md, claims.AgentID); err != nil {
		return ctx, err
	}

	// inject agentID into context
	ctx = context.WithValue(ctx, agentIDKey, claims.AgentID)

	return ctx, nil
}

// checkVersion refuses the call of an agent that does not tell the version of the
// protocol the server speaks. The agentID is 0 while it is not known.
func (a *Authorizer) checkVersion(ctx context.Context, md metadata.MD, agentID int64) error {
	spoken := cut(first(md, proto.VersionHeader), maxVersion)
	if spoken == strconv.Itoa(int(proto.Version)) {
		return nil
	}
	hostname, address := cut(first(md, rpc.HostnameHeader), maxHostname), ""
	if from, ok := peer.FromContext(ctx); ok {
		address = from.Addr.String()
		if host, _, err := net.SplitHostPort(address); err == nil {
			address = host
		}
	}
	if a.refused.toTell(refusedAgent{agentID, address, hostname}, time.Now()) {
		log.Error().
			Int64("agent_id", agentID).
			Str("hostname", hostname).
			Str("address", address).
			Str("agent_version", spoken).
			Int32("server_version", proto.Version).
			Msg("an agent that speaks another version of the protocol is refused: it gets no work until it is of the server's release")
	}
	return proto.AgentVersionStatus(spoken)
}

func first(md metadata.MD, key string) string {
	if values := md.Get(key); len(values) > 0 {
		return values[0]
	}
	return ""
}

// cut gives at most the first most bytes of what an agent told; metadata is ASCII.
func cut(text string, most int) string {
	return text[:min(len(text), most)]
}

const (
	// Of the version and the name an agent refused tells no more is noted.
	maxVersion, maxHostname = 20, 64
	// The log is told again of an agent refused after refusedAgain.
	refusedAgain = time.Hour
	// At most maxRefused of the agents refused are kept in mind.
	maxRefused = 1000
)

// refusedAgent is an agent refused: its ID, 0 if it is not known yet, its address and
// the name of its machine: many may come from one address.
type refusedAgent struct {
	id      int64
	address string
	host    string
}

// refusals notes of which agents refused the log told: each of them calls again and
// again until it ends, and each time its container starts it anew.
type refusals struct {
	mu   sync.Mutex
	told map[refusedAgent]time.Time
}

// toTell tells whether the log is to tell of the agent now.
func (r *refusals) toTell(agent refusedAgent, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if at, ok := r.told[agent]; ok && now.Sub(at) < refusedAgain {
		return false
	}
	if r.told == nil || len(r.told) >= maxRefused {
		r.told = make(map[refusedAgent]time.Time)
	}
	r.told[agent] = now
	return true
}
