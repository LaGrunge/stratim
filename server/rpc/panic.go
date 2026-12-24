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

package rpc

import (
	"context"
	"fmt"
	"path"
	"runtime/debug"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var panics = promauto.NewCounterVec(prometheus.CounterOpts{
	Namespace: "stratim",
	Name:      "rpc_panics_total",
	Help:      "Calls of agents whose handler panicked, by method.",
}, []string{"method"})

// recoverUnary answers a call whose handler panics with codes.Internal, which
// agents try again a few times: the server serves on. It covers what runs in the
// goroutine of the call only.
func recoverUnary(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (_ any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = answerBroken(log.Logger, info.FullMethod, p)
		}
	}()
	return handler(ctx, req)
}

// recoverStream is recoverUnary for streams.
func recoverStream(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = answerBroken(log.Logger, info.FullMethod, p)
		}
	}()
	return handler(srv, stream)
}

// answerBroken tells of a panic in the log, and gives what the agent is told.
func answerBroken(logger zerolog.Logger, fullMethod string, p any) error {
	method := path.Base(fullMethod)
	panics.WithLabelValues(method).Inc()
	logger.Error().Str("method", method).Str("recovered", fmt.Sprint(p)).Str("stack", string(debug.Stack())).Msg("the handler of an agent's call panicked")
	return status.Error(codes.Internal, "internal error")
}
