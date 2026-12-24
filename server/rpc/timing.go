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
	"path"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"go.woodpecker-ci.org/woodpecker/v3/rpc/proto"
	"go.woodpecker-ci.org/woodpecker/v3/server/sli"
)

// timingInterceptor times each RPC into sli.RPC on the clock now, by
// method and the code it ends with; the long polls, Next, Wait and Inputs, wait
// for work rather than do it and are left out.
func timingInterceptor(now func() time.Time) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		switch info.FullMethod {
		case proto.Woodpecker_Next_FullMethodName, proto.Woodpecker_Wait_FullMethodName, proto.StratimOutputs_Inputs_FullMethodName:
			return handler(ctx, req)
		}
		start := now()
		resp, err := handler(ctx, req)
		sli.Since(sli.RPC.WithLabelValues(path.Base(info.FullMethod), status.Code(err).String()), start, now())
		return resp, err
	}
}
