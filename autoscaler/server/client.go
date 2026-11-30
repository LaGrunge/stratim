// Copyright 2023 Woodpecker Authors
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

package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"
	"golang.org/x/net/proxy"
	"golang.org/x/oauth2"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker"
)

// Client is what the autoscaler asks of the server: the queue, and the
// agents it runs.
type Client interface {
	QueueInfo() (*woodpecker.Info, error)
	AgentListWithOpts(opt woodpecker.AgentListOptions) ([]*woodpecker.Agent, error)
	AgentCreate(*woodpecker.Agent) (*woodpecker.Agent, error)
	AgentUpdate(*woodpecker.Agent) (*woodpecker.Agent, error)
	AgentDelete(int64) error
	AgentTasksList(int64) ([]*woodpecker.Task, error)
}

// NewClient returns a new client from the CLI context.
func NewClient(ctx context.Context, c *cli.Command) (Client, error) {
	httpClient, serverURL, err := NewHTTPClient(ctx, c)
	if err != nil {
		return nil, err
	}
	return woodpecker.NewClient(serverURL, httpClient), nil
}

// NewHTTPClient returns the HTTP client of the server, which carries its
// token, and the server's address, from the CLI context.
func NewHTTPClient(ctx context.Context, c *cli.Command) (*http.Client, string, error) {
	var (
		skip        = c.Bool("skip-verify")
		socks       = c.String("socks-proxy")
		socksOff    = c.Bool("socks-proxy-off")
		serverToken = c.String("server-token")
		serverURL   = c.String("server-url")
	)
	serverURL = strings.TrimRight(serverURL, "/")

	if len(serverURL) == 0 {
		return nil, "", fmt.Errorf("please provide the woodpecker server address")
	}
	if len(serverToken) == 0 {
		return nil, "", fmt.Errorf("please provide a woodpecker access token")
	}

	// attempt to find system CA certs
	certs, err := x509.SystemCertPool()
	if err != nil {
		log.Error().Err(err).Msg("ca certs not found")
	}
	tlsConfig := &tls.Config{
		RootCAs:            certs,
		InsecureSkipVerify: skip,
	}

	config := new(oauth2.Config)
	client := config.Client(
		ctx,
		&oauth2.Token{
			AccessToken: serverToken,
		},
	)

	trans, _ := client.Transport.(*oauth2.Transport)

	if len(socks) != 0 && !socksOff {
		dialer, err := proxy.SOCKS5("tcp", socks, nil, proxy.Direct)
		if err != nil {
			return nil, "", err
		}
		contextDialer, ok := dialer.(proxy.ContextDialer)
		if !ok {
			return nil, "", fmt.Errorf("failed to create SOCKS5 dialer with context support")
		}
		trans.Base = &http.Transport{
			TLSClientConfig: tlsConfig,
			Proxy:           http.ProxyFromEnvironment,
			DialContext:     contextDialer.DialContext,
		}
	} else {
		trans.Base = &http.Transport{
			TLSClientConfig: tlsConfig,
			Proxy:           http.ProxyFromEnvironment,
		}
	}

	return client, serverURL, nil
}
