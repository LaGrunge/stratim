// Copyright 2022 Woodpecker Authors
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

package woodpecker

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.woodpecker-ci.org/woodpecker/v3/woodpecker-go/woodpecker/httputil"
)

const (
	pathLogLevel = "%s/api/log-level"
	pathVersion  = "%s/api/version"

	//nolint:godot
	// TODO: implement endpoints
	// pathFeed           = "%s/api/user/feed"
)

// ClientError is an answer of the server that is not a success. Of API v2,
// the error the body tells: Code names it (the codes are open), Retryable
// tells whether the same request may succeed when sent again, after
// RetryAfter if that is known.
type ClientError struct {
	StatusCode int
	Message    string
	Code       string
	Param      string
	Scope      string
	Retryable  bool
	RetryAfter time.Duration
	// PipelineID is the id of the pipeline to wait for instead, of a conflict of a
	// restart; of a timeout, of the pipeline that was made.
	PipelineID int64
	// Settings are those that hold now, of a change refused as they were others.
	Settings *SettingsView
	// Plan is what a restart does now, of a 409 to one with the key of another plan.
	Plan *RestartPlan
}

func (e *ClientError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("client error %d %s: %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("client error %d: %s", e.StatusCode, cmp.Or(e.Message, http.StatusText(e.StatusCode)))
}

// apiError is the body of an error of API v2.
type apiError struct {
	Error struct {
		Code        string `json:"code"`
		Message     string `json:"message"`
		Param       string `json:"param"`
		Scope       string `json:"scope"`
		Retryable   bool   `json:"retryable"`
		RetryAfterS int64  `json:"retry_after_s"`
		PipelineID  int64  `json:"pipeline_id"`

		Settings *SettingsView `json:"settings"`
		Plan     *RestartPlan  `json:"plan"`
	} `json:"error"`
}

// newClientError is the error of an answer with the body: of API v2 the
// error the body tells, else the body as the message.
func newClientError(resp *http.Response, body []byte) *ClientError {
	e := &ClientError{StatusCode: resp.StatusCode, Message: string(body)}
	after := resp.Header.Get("Retry-After")
	if s, err := strconv.ParseInt(after, 10, 32); err == nil {
		e.RetryAfter = time.Duration(s) * time.Second
	} else if at, err := http.ParseTime(after); err == nil {
		e.RetryAfter = max(0, time.Until(at))
	}
	var v2 apiError
	if json.Unmarshal(body, &v2) == nil && v2.Error.Code != "" {
		e.Code, e.Message, e.Param, e.Scope = v2.Error.Code, v2.Error.Message, v2.Error.Param, v2.Error.Scope
		e.Retryable = v2.Error.Retryable
		if v2.Error.RetryAfterS > 0 {
			e.RetryAfter = time.Duration(v2.Error.RetryAfterS) * time.Second
		}
		e.PipelineID = v2.Error.PipelineID
		e.Settings = v2.Error.Settings
		e.Plan = v2.Error.Plan
	}
	return e
}

// Option is an option of NewClientWithContext.
type Option func(*client)

// ReadsAgain has the reads of the client sent again too when their answer is
// lost, after the waits of a start.
func ReadsAgain() Option { return func(c *client) { c.readsAgain = true } }

type client struct {
	ctx    context.Context //nolint:containedctx // of all requests of the client, whose methods take none
	client *http.Client
	addr   string

	readsAgain bool
}

// New returns a client at the specified url.
func New(uri string) Client {
	return newClient(uri, http.DefaultClient)
}

// NewClient returns a client at the specified url.
func NewClient(uri string, cli *http.Client) Client {
	return newClient(uri, cli)
}

// NewClientWithContext is NewClient with the context of its requests: once
// that is done they end, and none is sent again.
func NewClientWithContext(ctx context.Context, uri string, cli *http.Client, options ...Option) Client {
	c := newClient(uri, cli)
	c.ctx = ctx
	for _, option := range options {
		option(c)
	}
	return c
}

func newClient(uri string, cli *http.Client) *client {
	return &client{ctx: context.Background(), client: httputil.WrapClient(cli, "go-client"), addr: strings.TrimSuffix(uri, "/")}
}

// SetClient sets the http.Client.
func (c *client) SetClient(client *http.Client) {
	c.client = client
}

// SetAddress sets the server address.
func (c *client) SetAddress(addr string) {
	c.addr = addr
}

// Version returns the version of the server.
func (c *client) Version() (*Version, error) {
	out := new(Version)
	uri := fmt.Sprintf(pathVersion, c.addr)
	err := c.get(uri, out)
	return out, err
}

// LogLevel returns the current logging level.
func (c *client) LogLevel() (*LogLevel, error) {
	out := new(LogLevel)
	uri := fmt.Sprintf(pathLogLevel, c.addr)
	err := c.get(uri, out)
	return out, err
}

// SetLogLevel sets the logging level of the server.
func (c *client) SetLogLevel(in *LogLevel) (*LogLevel, error) {
	out := new(LogLevel)
	uri := fmt.Sprintf(pathLogLevel, c.addr)
	err := c.post(uri, in, out)
	return out, err
}

//
// HTTP request helper functions.
//

// Helper function for making an http GET request.
func (c *client) get(rawURL string, out any) error {
	if !c.readsAgain {
		return c.do(rawURL, http.MethodGet, nil, out)
	}
	_, err := c.again(readLimit, func(ctx context.Context) (lostAnswer, error) {
		return c.once(ctx, rawURL, http.MethodGet, "", nil, out)
	})
	return err
}

// Helper function for making an http POST request.
func (c *client) post(rawURL string, in, out any) error {
	return c.do(rawURL, http.MethodPost, in, out)
}

// Helper function for making an http PATCH request.
func (c *client) patch(rawURL string, in, out any) error {
	return c.do(rawURL, http.MethodPatch, in, out)
}

// Helper function for making an http DELETE request.
func (c *client) delete(rawURL string) error {
	return c.do(rawURL, http.MethodDelete, nil, nil)
}

// Helper function to make an http request.
func (c *client) do(rawURL, method string, in, out any) error {
	body, err := c.open(rawURL, method, in)
	if err != nil {
		return err
	}
	defer body.Close()
	if out != nil {
		return json.NewDecoder(body).Decode(out)
	}
	return nil
}

// Helper function to open an http request.
func (c *client) open(rawURL, method string, in any) (io.ReadCloser, error) {
	req, err := newRequest(c.ctx, rawURL, method, in)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if err := answerError(resp); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp.Body, nil
}

// newRequest is a request with in, unless that is nil, as its JSON body.
func newRequest(ctx context.Context, rawURL, method string, in any) (*http.Request, error) {
	if in == nil {
		return http.NewRequestWithContext(ctx, method, rawURL, nil)
	}
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// answerError is the error the answer tells, nil of a success.
func answerError(resp *http.Response) *ClientError {
	if resp.StatusCode <= http.StatusPartialContent {
		return nil
	}
	body, _ := io.ReadAll(resp.Body)
	return newClientError(resp, body)
}

// mapValues converts a map to `url.Values`.
func mapValues(params map[string]string) url.Values {
	values := url.Values{}
	for key, val := range params {
		values.Add(key, val)
	}
	return values
}
