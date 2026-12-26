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

package docker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"time"

	"github.com/containerd/errdefs/pkg/errhttp"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/rs/zerolog"
)

const (
	// How long the daemon may be away while a step runs.
	waitAway = 2 * time.Minute
	// The pause before it is asked again doubles from the first to the last. A wait
	// that held for the last one was a connection: the next loss is a new one.
	waitFirstPause = 500 * time.Millisecond
	waitLastPause  = 5 * time.Second
)

// daemonAway are the statuses of a proxy without its daemon.
var daemonAway = []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout}

var errNoAnswer = errors.New("the Docker daemon does not answer")

// waitEnd waits for the container to end and gives its state. A connection that is lost
// says nothing of the container: the daemon is asked again.
func (e *docker) waitEnd(ctx context.Context, logger zerolog.Logger, id string) (*container.State, error) {
	var lost time.Time
	first := cmp.Or(e.waitPause, waitFirstPause)
	pause := first
	for {
		var limit time.Duration
		if !lost.IsZero() {
			limit = max(waitAway-time.Since(lost), time.Nanosecond)
		}
		state, held, err := e.waitOnce(ctx, id, limit)
		switch {
		case err == nil:
			return state, nil
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case !connectionLost(err):
			return nil, err
		}
		if lost.IsZero() || held >= waitLastPause {
			lost, pause = time.Now(), first
		}
		if away := time.Since(lost); away+pause >= waitAway {
			return nil, fmt.Errorf("lost the connection to the Docker daemon while the step ran, for %s: %w", away.Round(time.Second), err)
		}
		logger.Warn().Err(err).Msgf("lost the connection to the Docker daemon while a step runs: asking again in %s", pause)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
		pause = min(pause+pause, waitLastPause)
	}
}

// waitOnce is one wait for the end of the container, and for how long it held. The daemon
// has to take it within limit; zero is none.
func (e *docker) waitOnce(ctx context.Context, id string, limit time.Duration) (_ *container.State, held time.Duration, _ error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	inTime := func() bool { return true }
	if limit > 0 {
		inTime = time.AfterFunc(limit, func() { cancel(errNoAnswer) }).Stop
	}
	wait := e.client.ContainerWait(ctx, id, client.ContainerWaitOptions{}) // until it is taken
	if !inTime() {
		return nil, 0, errNoAnswer
	}

	taken := time.Now()
	select {
	case resp := <-wait.Result:
		if resp.Error != nil {
			return nil, time.Since(taken), fmt.Errorf("ContainerWait error: %s", resp.Error.Message)
		}
	case err := <-wait.Error:
		return nil, time.Since(taken), err
	case <-ctx.Done():
		return nil, time.Since(taken), ctx.Err()
	}

	info, err := e.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, time.Since(taken), err
	}
	return info.Container.State, time.Since(taken), nil
}

// connectionLost tells an error of the connection to the daemon from an answer of it. The
// client marks that of a request, not that of an answer that is cut off. A proxy that finds
// the daemon away answers for it, with a status the daemon does not give here.
func connectionLost(err error) bool {
	_, network := errors.AsType[net.Error](err)
	return network || client.IsErrConnectionFailed(err) || errors.Is(err, errNoAnswer) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		slices.ContainsFunc(daemonAway, func(status int) bool { return errors.Is(err, errhttp.ToNative(status)) })
}
