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

package outputs

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	blob_s3 "go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
	"go.woodpecker-ci.org/woodpecker/v3/server/jobs"
	"go.woodpecker-ci.org/woodpecker/v3/server/model"
	"go.woodpecker-ci.org/woodpecker/v3/server/store"
	"go.woodpecker-ci.org/woodpecker/v3/server/store/datastore"
	store_types "go.woodpecker-ci.org/woodpecker/v3/server/store/types"
)

var testOptions = Options{
	MaxStep: 1 << 20, MaxFile: 1 << 19, MaxFiles: 100, Keep: 24 * time.Hour, ReadTimeout: time.Minute,
}

// testEnv is a service on a store with a workflow of steps that declare
// outputs, at a time of its own.
type testEnv struct {
	*Service
	t     *testing.T
	store store.Store
	blobs blob.Store
	at    time.Time
}

func directory(t *testing.T) blob.Store {
	s, err := file.New(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	return s
}

// bucket is a store in the service the tests are given, with links.
func bucket(t *testing.T) blob.Store {
	endpoint := os.Getenv("STRATIM_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("STRATIM_TEST_S3_ENDPOINT is not set")
	}
	conf, err := awsconfig.LoadDefaultConfig(t.Context(), awsconfig.WithRegion("us-east-1"))
	require.NoError(t, err)
	client := s3.NewFromConfig(conf, func(o *s3.Options) { o.BaseEndpoint, o.UsePathStyle = &endpoint, true })
	_, err = client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: aws.String("stratim-test")})
	if _, owned := errors.AsType[*types.BucketAlreadyOwnedByYou](err); !owned {
		if _, exists := errors.AsType[*types.BucketAlreadyExists](err); !exists {
			require.NoError(t, err)
		}
	}
	s, err := blob_s3.New(t.Context(), blob_s3.Options{
		Bucket: "stratim-test", Prefix: "outputs/" + strings.ToLower(rand.Text()), Endpoint: endpoint, PathStyle: true,
	})
	require.NoError(t, err)
	return s
}

func newTestEnv(t *testing.T, blobs blob.Store, opts Options) *testEnv {
	t.Helper()
	s := datastore.NewTestStore(t)
	for _, name := range []string{"one", "two"} { // of ids 1 and 2
		require.NoError(t, s.CreateRepo(&model.Repo{Owner: "o", Name: name, FullName: "o/" + name, ForgeRemoteID: model.ForgeRemoteID(name)}))
	}
	service, err := New(s, s, blobs, opts)
	require.NoError(t, err)
	env := &testEnv{Service: service, t: t, store: s, blobs: blobs, at: time.Now()}
	service.now = func() time.Time { return env.at }
	return env
}

// step has a step of a repo that declares the outputs, its workflow handed
// out.
func (env *testEnv) step(repoID int64, names ...string) Step {
	env.t.Helper()
	uuid := rand.Text()
	p := &model.Pipeline{RepoID: repoID}
	require.NoError(env.t, env.store.CreatePipeline(p))
	step := &model.Step{PipelineID: p.ID, UUID: uuid, PID: 2, PPID: 1, State: model.StatusRunning}
	workflow := &model.Workflow{PipelineID: p.ID, PID: 1, State: model.StatusRunning, Children: []*model.Step{step}}
	require.NoError(env.t, env.store.WorkflowsCreate([]*model.Workflow{workflow}))
	var declared []Declaration
	for _, name := range names {
		declared = append(declared, Declaration{StepUUID: uuid, Name: name})
	}
	require.NoError(env.t, env.Declare(workflow, declared, true))
	return Step{Step: step, Workflow: workflow, RepoID: repoID, AgentID: 1, OrgID: 1}
}

func sum(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:])
}

func contentOf(s string) Content { return Content{SHA256: sum(s), Size: int64(len(s))} }

// send writes the contents as an agent does and gives how many it had to.
func (env *testEnv) send(step Step, contents ...string) int {
	env.t.Helper()
	asked := make([]Content, len(contents))
	for i, c := range contents {
		asked[i] = contentOf(c)
	}
	uploads, err := env.Upload(env.t.Context(), step, asked)
	require.NoError(env.t, err)
	require.Len(env.t, uploads, len(contents))
	n := 0
	for i, u := range uploads {
		switch {
		case u.Have:
			continue
		case u.Link != nil:
			req, err := http.NewRequestWithContext(env.t.Context(), u.Link.Method, u.Link.URL, strings.NewReader(contents[i]))
			require.NoError(env.t, err)
			for name, value := range u.Link.Header {
				req.Header.Set(name, value)
			}
			resp, err := http.DefaultClient.Do(req)
			require.NoError(env.t, err)
			resp.Body.Close()
			require.Contains(env.t, []int{http.StatusOK, http.StatusPreconditionFailed}, resp.StatusCode)
		default:
			require.NoError(env.t, env.Put(env.t.Context(), step, u.BlobID, strings.NewReader(contents[i])))
		}
		n++
	}
	return n
}

// keptOf is an output kept of the files, each path with its content.
func keptOf(name string, files ...[2]string) *model.OutputResult {
	r := &model.OutputResult{Name: name, State: model.OutputKept}
	for _, f := range files {
		r.Files = append(r.Files, model.OutputFile{Path: f[0], SHA256: sum(f[1]), Size: int64(len(f[1])), Mode: 0o100644})
	}
	return r
}

func (env *testEnv) output(step Step, name string) *model.StepOutput {
	env.t.Helper()
	rows, err := env.store.OutputsOfStep(step.ID)
	require.NoError(env.t, err)
	for _, o := range rows {
		if o.Name == name {
			return o
		}
	}
	env.t.Fatalf("no output %s", name)
	return nil
}

func (env *testEnv) objects() int {
	env.t.Helper()
	page, err := env.blobs.List(env.t.Context(), "outputs/", "", blob.MaxListLimit)
	require.NoError(env.t, err)
	return len(page.Objects)
}

func TestOutputsKept(t *testing.T) {
	for name, store := range map[string]func(*testing.T) blob.Store{"directory": directory, "bucket": bucket} {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, store(t), testOptions)
			assert.True(t, env.tryLinks(t.Context()))
			assert.Equal(t, name == "bucket", env.putLinks.Load())
			step := env.step(1, "logs", "packages", "cores")

			assert.Equal(t, 3, env.send(step, "a log", "", "a log"), "the second time to where it is")
			results := func() []*model.OutputResult {
				return []*model.OutputResult{
					keptOf("logs", [2]string{"b/a.log", "a log"}, [2]string{"a/ä.log", "a log"}, [2]string{"empty", ""}),
					{Name: "cores", State: model.OutputEmpty},
				}
			}
			for range 2 { // told again, the answer lost
				missing, err := env.Publish(t.Context(), step, results())
				require.NoError(t, err)
				assert.Empty(t, missing)
			}
			assert.Equal(t, 2, env.objects())
			logs := env.output(step, "logs")
			assert.Equal(t, model.OutputKept, logs.State)
			assert.EqualValues(t, 10, logs.Size)
			assert.Equal(t, env.at.Add(24*time.Hour).Unix(), logs.Expires)
			assert.Equal(t, sum(fmt.Sprintf("%s 5 644 a/ä.log\n%s 5 644 b/a.log\n%s 0 644 empty\n", sum("a log"), sum("a log"), sum(""))), logs.Digest)
			assert.Equal(t, model.OutputEmpty, env.output(step, "cores").State)
			assert.Equal(t, model.OutputPending, env.output(step, "packages").State)

			stored, err := env.store.FileSetFile(logs.SetID, "a/ä.log")
			require.NoError(t, err)
			assert.Equal(t, "a log", env.read(stored))

			// another step of the repo has it
			other := env.step(1, "logs")
			assert.Zero(t, env.send(other, "a log"))
			_, err = env.Publish(t.Context(), other, []*model.OutputResult{keptOf("logs", [2]string{"a", "a log"})})
			require.NoError(t, err)
			assert.Equal(t, 2, env.objects())
		})
	}
}

// read reads the file as a user does.
func (env *testEnv) read(stored *model.StoredFile) string {
	env.t.Helper()
	link, err := env.ReadLink(env.t.Context(), stored)
	if errors.Is(err, blob.ErrUnsupported) {
		r, err := env.Open(env.t.Context(), stored)
		require.NoError(env.t, err)
		defer r.Close()
		b, err := io.ReadAll(r)
		require.NoError(env.t, err)
		return string(b)
	}
	require.NoError(env.t, err)
	req, err := http.NewRequestWithContext(env.t.Context(), http.MethodGet, link, nil)
	require.NoError(env.t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(env.t, err)
	defer resp.Body.Close()
	assert.Equal(env.t, Disposition(stored), resp.Header.Get("Content-Disposition"))
	assert.Equal(env.t, ContentType, resp.Header.Get("Content-Type"))
	b, err := io.ReadAll(resp.Body)
	require.NoError(env.t, err)
	return string(b)
}

func TestPublishTellsWhatIsMissing(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1, "logs")
	env.send(step, "one")
	_, err := env.Upload(t.Context(), step, []Content{contentOf("two")}) // asked for, not written
	require.NoError(t, err)
	logs := func() []*model.OutputResult {
		return []*model.OutputResult{keptOf("logs", [2]string{"1", "one"}, [2]string{"2", "two"}, [2]string{"3", "three"})}
	}
	missing, err := env.Publish(t.Context(), step, logs())
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{sum("two"), sum("three")}, missing)
	assert.Equal(t, model.OutputPending, env.output(step, "logs").State)
	assert.Equal(t, 2, env.send(step, "two", "three"))
	missing, err = env.Publish(t.Context(), step, logs())
	require.NoError(t, err)
	assert.Empty(t, missing)

	_, err = env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"1", "one"})})
	require.ErrorIs(t, err, store_types.ErrOutputSettled)
}

func TestContentsOfOtherRepos(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1, "logs", "more")
	env.send(step, "secret")
	_, err := env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"1", "secret"})})
	require.NoError(t, err)

	other := env.step(2, "logs")
	uploads, err := env.Upload(t.Context(), other, []Content{contentOf("secret")})
	require.NoError(t, err)
	require.False(t, uploads[0].Have)
	missing, err := env.Publish(t.Context(), other, []*model.OutputResult{keptOf("logs", [2]string{"1", "secret"})})
	require.NoError(t, err)
	assert.Equal(t, []string{sum("secret")}, missing)

	require.ErrorIs(t, env.Put(t.Context(), step, uploads[0].BlobID, strings.NewReader("secret")), ErrInvalid, "a blob of another step")
	other.AnyRepo = true
	uploads, err = env.Upload(t.Context(), other, []Content{contentOf("secret")})
	require.NoError(t, err)
	assert.True(t, uploads[0].Have)
}

func TestPut(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1, "logs")
	uploads, err := env.Upload(t.Context(), step, []Content{contentOf("one"), contentOf("two")})
	require.NoError(t, err)
	one, two := uploads[0].BlobID, uploads[1].BlobID
	require.ErrorIs(t, env.Put(t.Context(), step, one, strings.NewReader("eno")), blob.ErrMismatch)
	require.NoError(t, env.Put(t.Context(), step, one, strings.NewReader("one")))
	require.NoError(t, env.Put(t.Context(), step, one, strings.NewReader("one")), "again, its answer lost")
	uploads, err = env.Upload(t.Context(), step, []Content{contentOf("one"), contentOf("two")})
	require.NoError(t, err)
	assert.True(t, uploads[0].Have)
	assert.Equal(t, two, uploads[1].BlobID, "the same one")

	env.at = env.at.Add(writableFor + time.Minute)
	uploads, err = env.Upload(t.Context(), step, []Content{contentOf("two")})
	require.NoError(t, err)
	assert.NotEqual(t, two, uploads[0].BlobID)
	env.at = env.at.Add(writeExpiry)
	require.ErrorIs(t, env.Put(t.Context(), step, two, strings.NewReader("two")), ErrGone)
}

func TestWhatIsRefused(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1, "logs", "cores")
	big := Content{SHA256: sum("big"), Size: testOptions.MaxFile}
	for name, contents := range map[string][]Content{
		"too many":        make([]Content, MaxUpload+1),
		"no SHA-256":      {{SHA256: "abc"}},
		"upper case":      {{SHA256: strings.ToUpper(sum("a"))}},
		"a negative size": {{SHA256: sum("a"), Size: -1}},
		"too large":       {{SHA256: sum("a"), Size: testOptions.MaxFile + 1}},
	} {
		_, err := env.Upload(t.Context(), step, contents)
		assert.ErrorIs(t, err, ErrInvalid, name)
	}
	many := &model.OutputResult{Name: "logs", State: model.OutputKept}
	for i := range testOptions.MaxFiles + 1 {
		many.Files = append(many.Files, model.OutputFile{Path: fmt.Sprint(i), SHA256: sum(""), Mode: 0o644})
	}
	bigFile := func(path string) model.OutputFile {
		return model.OutputFile{Path: path, SHA256: sum(path), Size: big.Size}
	}
	for name, results := range map[string][]*model.OutputResult{
		"an unknown state":     {{Name: "logs", State: "done"}},
		"pending":              {{Name: "logs", State: model.OutputPending}},
		"kept without a file":  {{Name: "logs", State: model.OutputKept}},
		"failed with files":    {{Name: "logs", State: model.OutputFailed, Files: []model.OutputFile{bigFile("a")}}},
		"twice":                {{Name: "logs", State: model.OutputEmpty}, {Name: "logs", State: model.OutputEmpty}},
		"a path twice":         {keptOf("logs", [2]string{"a", "1"}, [2]string{"a", "2"})},
		"a path out of it":     {keptOf("logs", [2]string{"../a", "1"})},
		"too many files":       {many},
		"too large altogether": {{Name: "logs", State: model.OutputKept, Files: []model.OutputFile{bigFile("a"), bigFile("b"), bigFile("c")}}},
	} {
		_, err := env.Publish(t.Context(), step, results)
		assert.ErrorIs(t, err, ErrInvalid, name)
	}
	_, err := env.Publish(t.Context(), step, []*model.OutputResult{{Name: "other", State: model.OutputEmpty}})
	require.ErrorIs(t, err, ErrInvalid, "not declared")
	_, err = env.Upload(t.Context(), env.step(1), []Content{contentOf("a")})
	require.ErrorIs(t, err, ErrOver, "a step that declares none")

	// a long reason is cut between letters
	_, err = env.Publish(t.Context(), step, []*model.OutputResult{{Name: "cores", State: model.OutputFailed, Reason: strings.Repeat("ä", maxReason) + "\xff"}})
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("ä", maxReason/2), env.output(step, "cores").Reason)
}

// What an earlier call kept counts for the limits of the step.
func TestLimitsOfAllCalls(t *testing.T) {
	opts := testOptions
	opts.MaxFiles = 1
	env := newTestEnv(t, directory(t), opts)
	step := env.step(1, "a", "b")
	env.send(step, "x")
	_, err := env.Publish(t.Context(), step, []*model.OutputResult{keptOf("a", [2]string{"1", "x"})})
	require.NoError(t, err)
	_, err = env.Publish(t.Context(), step, []*model.OutputResult{keptOf("a", [2]string{"1", "x"})})
	require.NoError(t, err, "the same again")
	_, err = env.Publish(t.Context(), step, []*model.OutputResult{keptOf("b", [2]string{"1", "x"})})
	require.ErrorIs(t, err, ErrInvalid)
}

func TestRoom(t *testing.T) {
	opts := testOptions
	opts.MaxTotal = 10
	env := newTestEnv(t, directory(t), opts)
	step, other := env.step(1, "logs"), env.step(2, "logs")
	assert.Empty(t, env.Limits().Refused)
	env.send(step, "12345678")
	_, err := env.Upload(t.Context(), other, []Content{contentOf("abc")})
	require.ErrorIs(t, err, ErrRefused)
	assert.Zero(t, env.send(step, "12345678"), "what is there takes no room")
	env.send(other, "ab")
	assert.Empty(t, env.Limits().Refused, "full, not over it")
	env.room.used++
	assert.Contains(t, env.Limits().Refused, "they may take")
	require.NoError(t, env.count(t.Context()))
	assert.EqualValues(t, 10, env.room.used)
	assert.Zero(t, env.room.pending)

	opts = testOptions
	opts.MinFree = 1 << 60
	assert.Contains(t, newTestEnv(t, directory(t), opts).Limits().Refused, "has to have")
}

// What did not work out is told also while the store of blobs does not work,
// with why it did not, but not where that is.
func TestStoreThatDoesNotWork(t *testing.T) {
	for _, broken := range []error{errors.New("no disk at /srv/blobs"), fmt.Errorf("%w: /srv/blobs", blob.ErrTemporary)} {
		env := newTestEnv(t, blob.Unusable(broken), testOptions)
		step := env.step(1, "a", "b", "c")
		refused := env.Limits().Refused
		assert.Contains(t, refused, "its blob store does not work now")
		assert.NotContains(t, refused, "/srv")
		require.ErrorIs(t, env.hasRoom(0), broken)
		require.ErrorIs(t, env.hasRoom(0), ErrRefused)
		_, err := env.Publish(t.Context(), step, []*model.OutputResult{
			{Name: "a", State: model.OutputFailed, Reason: refused}, {Name: "b", State: model.OutputEmpty},
		})
		require.NoError(t, err)
		assert.Equal(t, refused, env.output(step, "a").Reason)
		assert.EqualValues(t, 1, testutil.ToFloat64(env.metrics.published.WithLabelValues("failed")))
		assert.EqualValues(t, 1, testutil.ToFloat64(env.metrics.published.WithLabelValues("empty")))
		assert.Zero(t, testutil.ToFloat64(env.metrics.published.WithLabelValues("kept")))
		_, err = env.Publish(t.Context(), step, []*model.OutputResult{keptOf("c", [2]string{"a", "a"})})
		require.ErrorIs(t, err, broken)
	}
}

// disk is a store on a disk with as much left as free tells.
type disk struct {
	blob.Store
	free atomic.Int64
	// put is called with what a Put reads, if not nil.
	put func(io.Reader)
}

func (d *disk) Free() (int64, error) { return d.free.Load(), nil }

func (d *disk) Put(ctx context.Context, key string, r io.Reader, size int64, opts blob.PutOptions) (blob.Written, error) {
	if d.put != nil {
		d.put(r)
	}
	return d.Store.Put(ctx, key, r, size, opts)
}

// What others were given to write is not free, though it is not written yet.
func TestRoomOfWhatIsPromised(t *testing.T) {
	d := &disk{Store: directory(t)}
	d.free.Store(100)
	opts := testOptions
	opts.MinFree = 40
	env := newTestEnv(t, d, opts)
	steps := []Step{env.step(1, "a"), env.step(1, "a"), env.step(1, "a")}
	first, err := env.Upload(t.Context(), steps[0], []Content{{sum("1"), 50}})
	require.NoError(t, err)
	_, err = env.Upload(t.Context(), steps[1], []Content{{sum("2"), 11}})
	require.ErrorIs(t, err, ErrRefused)
	require.NoError(t, env.count(t.Context()), "nor after it was counted")
	_, err = env.Upload(t.Context(), steps[1], []Content{{sum("2"), 11}})
	require.ErrorIs(t, err, ErrRefused)
	small, err := env.Upload(t.Context(), steps[1], []Content{contentOf("0123456789")})
	require.NoError(t, err)

	// another program filled the disk meanwhile
	d.free.Store(99)
	require.ErrorIs(t, env.Put(t.Context(), steps[1], small[0].BlobID, strings.NewReader("0123456789")), ErrRefused)
	require.ErrorIs(t, env.Put(t.Context(), steps[0], first[0].BlobID, strings.NewReader("")), ErrRefused)
	assert.Zero(t, env.objects())
	d.free.Store(100)

	// what comes is not counted twice: as promised and as taken
	d.put = func(r io.Reader) {
		_, err := io.ReadFull(r, make([]byte, 4))
		require.NoError(t, err)
		d.free.Add(-4)
		assert.NoError(t, env.hasRoom(0))
		assert.Error(t, env.hasRoom(1))
	}
	require.ErrorIs(t, env.Put(t.Context(), steps[1], small[0].BlobID, strings.NewReader("0123456789")), blob.ErrMismatch)
	assert.EqualValues(t, 60, env.room.pending)
	assert.Zero(t, env.room.arrived)
	d.put = nil
	d.free.Store(100)
	require.NoError(t, env.Put(t.Context(), steps[1], small[0].BlobID, strings.NewReader("0123456789")))
	assert.EqualValues(t, 50, env.room.pending)
}

// brokenFree panics when asked for the room it has left.
type brokenFree struct{ blob.Store }

func (brokenFree) Free() (int64, error) { panic("free") } //nolint:forbidigo

// A panic of a store on the way leaves the room as it was, and nothing locked.
func TestRoomAfterAPanic(t *testing.T) {
	opts := testOptions
	opts.MaxTotal = 10
	env := newTestEnv(t, directory(t), opts)
	for range 3 { // more than fits in all
		assert.Panics(t, func() {
			_ = env.reserve(t.Context(), 8, func() error { panic("create") }) //nolint:forbidigo
		})
	}
	assert.Zero(t, env.room.used)
	assert.Zero(t, env.room.pending)
	assert.Zero(t, env.room.creating)
	env.send(env.step(1, "logs"), "12345678")

	env.Service.blobs = brokenFree{env.Service.blobs}
	for range 2 {
		assert.Panics(t, func() { _ = env.reserve(t.Context(), 1, func() error { return nil }) })
		assert.Panics(t, func() { _ = env.hasRoom(0) })
	}
	assert.EqualValues(t, 8, env.room.used)
}

// Of many calls at once only as many are let in as there is room for.
func TestRoomAtOnce(t *testing.T) {
	opts := testOptions
	opts.MaxTotal = 100
	env := newTestEnv(t, directory(t), opts)
	var steps []Step
	for range 20 {
		steps = append(steps, env.step(1, "a"))
	}
	var given atomic.Int64
	var group sync.WaitGroup
	for i, step := range steps {
		group.Go(func() {
			_, err := env.Upload(t.Context(), step, []Content{{sum(fmt.Sprint(i)), 30}})
			if err == nil {
				given.Add(1)
				return
			}
			assert.ErrorIs(t, err, ErrRefused)
		})
	}
	group.Wait()
	assert.EqualValues(t, 3, given.Load())
}

// A step takes no more than it may, however it asks, and what it does not write
// is free again soon after its workflow ended.
func TestUploadLimits(t *testing.T) {
	opts := testOptions
	opts.MaxStep, opts.MaxFile, opts.MaxFiles, opts.MaxTotal = 100, 60, 3, 150
	env := newTestEnv(t, directory(t), opts)
	step, other := env.step(1, "a", "b"), env.step(2, "a")
	upload := func(step Step, contents ...Content) error {
		_, err := env.Upload(t.Context(), step, contents)
		return err
	}
	require.ErrorIs(t, upload(step, Content{sum("1"), 60}, Content{sum("2"), 41}), ErrInvalid, "in one call")
	require.NoError(t, upload(step, Content{sum("1"), 60}))
	require.NoError(t, upload(step, Content{sum("1"), 60}), "the same again")
	require.ErrorIs(t, upload(step, Content{sum("2"), 41}), ErrInvalid, "in two")
	require.NoError(t, upload(step, Content{sum(""), 0}, Content{sum("3"), 1}))
	require.ErrorIs(t, upload(step, Content{sum("4"), 0}), ErrInvalid, "a fourth file")
	require.NoError(t, upload(other, Content{sum("5"), 60}), "another repo still may")
	require.ErrorIs(t, upload(env.step(2, "a"), Content{sum("6"), 60}), ErrRefused)

	step.Workflow.State, step.Workflow.Finished = model.StatusKilled, env.at.Unix()
	require.NoError(t, env.store.WorkflowUpdate(step.Workflow))
	env.at = env.at.Add(lateFor + time.Minute)
	require.NoError(t, env.Sweep(t.Context()))
	require.NoError(t, upload(env.step(2, "a"), Content{sum("6"), 60}))

	// what is kept already counts too
	kept := env.step(2, "a", "b")
	big := strings.Repeat("x", 25)
	env.send(kept, big)
	_, err := env.Publish(t.Context(), kept, []*model.OutputResult{keptOf("a", [2]string{"1", big}, [2]string{"2", big}, [2]string{"3", big})})
	require.NoError(t, err)
	require.ErrorIs(t, upload(kept, Content{sum("7"), 1}), ErrInvalid)
	_, err = env.Publish(t.Context(), kept, []*model.OutputResult{{Name: "b", State: model.OutputEmpty}})
	require.NoError(t, err)
	require.ErrorIs(t, upload(kept, Content{sum("7"), 0}), ErrOver, "all are told of")
}

// slowly gives a byte each time it is asked, after a while.
type slowly struct{ after time.Duration }

func (s slowly) Read(p []byte) (int, error) {
	time.Sleep(s.after)
	p[0] = 'x'
	return 1, nil
}

func TestPutDeadline(t *testing.T) {
	assert.Equal(t, time.Minute, putFor(0))
	assert.Equal(t, time.Minute+2*time.Second, putFor(1<<20))
	assert.Equal(t, putLongest, putFor(1<<40))
	assert.Less(t, writableFor+writeExpiry+putWait+putLongest, abandonAfter-4*time.Hour, "nobody writes a key that is forgotten")

	putting(t, directory(t), func(t *testing.T, s *Service, step Step, _ *only) {
		start := time.Now()
		require.ErrorIs(t, s.Put(t.Context(), step, 1, slowly{50 * time.Second}), ErrSlow)
		assert.Less(t, time.Since(start), 2*time.Minute)
		assert.Empty(t, s.puts.shares, "its turn is over")
	})
}

// putting runs fn with a step that is to write blob 1 of 1000 bytes, at the time
// of a synctest.
func putting(t *testing.T, blobs blob.Store, fn func(*testing.T, *Service, Step, *only)) {
	env := newTestEnv(t, blobs, testOptions)
	step := env.step(1, "a")
	synctest.Test(t, func(t *testing.T) {
		o := &only{OutputStore: env.store}
		o.is(model.BlobPending, step)
		fn(t, &Service{store: o, blobs: blobs, opts: testOptions, now: time.Now, puts: newTurns(), metrics: newMetrics()}, step, o)
	})
}

// only is a store with a blob, and with an output pending of any step.
type only struct {
	store.OutputStore
	blob atomic.Pointer[model.Blob]
}

func (o *only) is(state model.BlobState, step Step) {
	o.blob.Store(&model.Blob{ID: 1, Key: "outputs/slow", SHA256: sum("a"), Size: 1000, StepID: step.ID, Attempt: 1, State: state, Created: time.Now().Unix()})
}

func (o *only) BlobGet(int64) (*model.Blob, error) { return o.blob.Load(), nil }

func (o *only) OutputsOfStep(id int64) ([]*model.StepOutput, error) {
	return []*model.StepOutput{{StepID: id, Attempt: 1, State: model.OutputPending}}, nil
}

// hanging is a store that takes all bytes and does not answer then.
type hanging struct{ blob.Store }

func (hanging) Put(ctx context.Context, _ string, r io.Reader, size int64, _ blob.PutOptions) (blob.Written, error) {
	if _, err := io.CopyN(io.Discard, r, size); err != nil {
		return blob.Written{}, err
	}
	<-ctx.Done()
	return blob.Written{}, ctx.Err()
}

func TestPutWhoseStoreDoesNotAnswer(t *testing.T) {
	putting(t, hanging{directory(t)}, func(t *testing.T, s *Service, step Step, _ *only) {
		err := s.Put(t.Context(), step, 1, slowly{time.Millisecond})
		require.ErrorIs(t, err, blob.ErrTemporary)
		require.NotErrorIs(t, err, ErrSlow)
	})
}

// What comes of a blob that is not pending any more hides nothing of what others
// were promised for long, and takes no turn.
func TestPutEndsWithItsBlob(t *testing.T) {
	for state, want := range map[model.BlobState]error{model.BlobDead: ErrGone, model.BlobDeleted: ErrGone, model.BlobStored: nil, model.BlobReady: nil} {
		putting(t, directory(t), func(t *testing.T, s *Service, step Step, o *only) {
			o.blob.Load().Size = 1 << 30
			wrote := make(chan error, 1)
			go func() { wrote <- s.Put(t.Context(), step, 1, slowly{time.Second}) }()
			time.Sleep(90 * time.Second)
			synctest.Wait()
			s.room.mu.Lock()
			assert.Positive(t, s.room.arrived)
			s.room.mu.Unlock()
			o.is(state, step)
			start := time.Now()
			require.ErrorIs(t, <-wrote, want)
			assert.LessOrEqual(t, time.Since(start), putLooks+time.Second)
			assert.Zero(t, s.room.arrived)
			assert.Empty(t, s.puts.shares)
		})
	}
}

// A store may read on after its Put: that counts no more.
func TestArrivalAfterTheEnd(t *testing.T) {
	r := new(room)
	a := &arrival{r: strings.NewReader("0123456789"), room: r}
	_, err := io.ReadFull(a, make([]byte, 4))
	require.NoError(t, err)
	assert.EqualValues(t, 4, r.arrived)
	a.end()
	_, err = io.ReadAll(a)
	require.NoError(t, err)
	assert.Zero(t, r.arrived)
	assert.True(t, a.all(10))
}

// A blob that an earlier run of the step was to write is not this one's.
func TestPutOfAnEarlierRun(t *testing.T) {
	putting(t, directory(t), func(t *testing.T, s *Service, step Step, o *only) {
		o.blob.Load().Attempt = 2
		require.ErrorIs(t, s.Put(t.Context(), step, 1, strings.NewReader("a")), ErrGone)
	})
}

func TestPutTurns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		turns := newTurns()
		var held []func()
		take := func(agent, org int64) error {
			done, err := turns.take(t.Context(), agent, org)
			if err == nil {
				held = append(held, done)
			}
			return err
		}
		took := func(n int, agent, org int64) {
			t.Helper()
			for range n {
				require.NoError(t, take(agent, org))
			}
		}
		took(3, 1, 7)
		start := time.Now()
		require.ErrorIs(t, take(1, 7), ErrBusy, "one agent does not take them all")
		assert.Equal(t, putWait, time.Since(start))
		took(1, 2, 7)
		require.ErrorIs(t, take(2, 7), ErrBusy, "nor the agents of one organization")
		require.ErrorIs(t, take(3, 7), ErrBusy)
		took(3, 4, model.IDNotSet)
		took(1, 5, model.IDNotSet)
		require.ErrorIs(t, take(6, 8), ErrBusy, "all are taken")

		waited := make(chan error, 1)
		go func() { waited <- take(6, 8) }()
		synctest.Wait()
		held[0]()
		require.NoError(t, <-waited)
		canceled, cancel := context.WithCancelCause(t.Context())
		cancel(nil)
		_, err := turns.take(canceled, 9, 9)
		require.ErrorIs(t, err, context.Canceled)
		for _, done := range held[1:] {
			done()
		}
		held = nil
		assert.Empty(t, turns.shares)
		assert.Empty(t, turns.all)

		took(3, 1, model.IDNotSet)
		took(3, 2, model.IDNotSet)
		require.ErrorIs(t, take(3, model.IDNotSet), ErrBusy, "nor those of the system")
		took(2, 3, 7)
	})
}

// A blob given up while its Put waits is not written, and one given up while it
// is written is not told to be there.
func TestPutOfABlobGivenUp(t *testing.T) {
	d := &disk{Store: directory(t)}
	env := newTestEnv(t, d, testOptions)
	step := env.step(1, "a")
	uploads, err := env.Upload(t.Context(), step, []Content{contentOf("one"), contentOf("two")})
	require.NoError(t, err)
	giveUp := func() {
		_, err := env.store.BlobsAbandon(env.at.Unix()+1, 0, 100)
		assert.NoError(t, err)
	}
	d.put = func(io.Reader) { giveUp() }
	require.ErrorIs(t, env.Put(t.Context(), step, uploads[0].BlobID, strings.NewReader("one")), ErrGone)

	uploads, err = env.Upload(t.Context(), step, []Content{contentOf("three")})
	require.NoError(t, err)
	d.put = func(io.Reader) { t.Error("it is written") }
	var held []func()
	for range PutsOfAgent {
		done, err := env.puts.take(t.Context(), step.AgentID, step.OrgID)
		require.NoError(t, err)
		held = append(held, done)
	}
	wrote := make(chan error, 1)
	go func() { wrote <- env.Put(t.Context(), step, uploads[0].BlobID, strings.NewReader("three")) }()
	require.Eventually(t, func() bool {
		env.puts.mu.Lock()
		defer env.puts.mu.Unlock()
		return env.puts.shares[sharer{agent: true, id: step.AgentID}].asking > PutsOfAgent
	}, 10*time.Second, time.Millisecond)
	giveUp()
	for _, done := range held {
		done()
	}
	require.ErrorIs(t, <-wrote, ErrGone)
}

// byLink are stores that agents write to by links: a directory behind a server
// of its own, and a real service.
var byLink = map[string]func(*testing.T) blob.Store{"faked": linked, "bucket": bucket}

type links struct {
	blob.Store
	url string
}

func (l links) SignPut(_ context.Context, key string, opts blob.SignPutOptions) (blob.SignedURL, error) {
	return blob.SignedURL{Method: http.MethodPut, URL: l.url + "/" + key, Header: map[string]string{"X-Sum": opts.SHA256}, Expires: time.Now().Add(opts.Expires)}, nil
}

func linked(t *testing.T) blob.Store {
	dir := directory(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := dir.Put(r.Context(), r.URL.Path[1:], r.Body, r.ContentLength, blob.PutOptions{SHA256: r.Header.Get("X-Sum"), IfAbsent: true})
		switch {
		case errors.Is(err, blob.ErrExists):
			w.WriteHeader(http.StatusPreconditionFailed)
		case err != nil:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return links{dir, srv.URL}
}

func (env *testEnv) put(link *blob.SignedURL, content string) int {
	env.t.Helper()
	req, err := http.NewRequestWithContext(env.t.Context(), link.Method, link.URL, strings.NewReader(content))
	require.NoError(env.t, err)
	for name, value := range link.Header {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(env.t, err)
	defer resp.Body.Close()
	return resp.StatusCode
}

// The first blob of a content was never written, the one given later is: that is
// the one found.
func TestPublishFindsWhatWasWrittenByLink(t *testing.T) {
	for name, store := range byLink {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, store(t), testOptions)
			require.True(t, env.tryLinks(t.Context()))
			require.True(t, env.putLinks.Load())
			step, other := env.step(1, "logs"), env.step(1, "logs")
			for _, s := range []Step{step, other} {
				_, err := env.Upload(t.Context(), s, []Content{contentOf("a log")})
				require.NoError(t, err)
			}
			env.at = env.at.Add(writableFor + time.Minute)
			// now the step has two, and the other one that is not written either
			uploads, err := env.Upload(t.Context(), step, []Content{contentOf("a log")})
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, env.put(uploads[0].Link, "a log"))
			missing, err := env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"a", "a log"})})
			require.NoError(t, err)
			assert.Empty(t, missing)
		})
	}
}

// What is written by a link after the blob was deleted is deleted too.
func TestSweepOfWhatIsWrittenLate(t *testing.T) {
	for name, store := range byLink {
		t.Run(name, func(t *testing.T) {
			env := newTestEnv(t, store(t), testOptions)
			require.True(t, env.tryLinks(t.Context()))
			step := env.step(1, "logs")
			uploads, err := env.Upload(t.Context(), step, []Content{contentOf("a log")})
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, env.put(uploads[0].Link, "a log"))
			_, err = env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"a", "a log"})})
			require.NoError(t, err)
			require.NoError(t, env.store.DeletePipeline(&model.Pipeline{ID: step.PipelineID, RepoID: 1}))
			require.NoError(t, env.Sweep(t.Context()))
			assert.Zero(t, env.objects())
			assert.Zero(t, env.room.used)

			require.Equal(t, http.StatusOK, env.put(uploads[0].Link, "a log"), "the link still works")
			assert.Equal(t, 1, env.objects())
			env.at = env.at.Add(abandonAfter + time.Minute)
			require.NoError(t, env.Sweep(t.Context()))
			assert.Zero(t, env.objects())
			_, err = env.store.BlobGet(1)
			require.ErrorIs(t, err, store_types.ErrRecordNotExist)
		})
	}
}

// With another store nothing is there already, and what is only in the old one
// is told to be lost; one moved with its objects is the same.
func TestAnotherStore(t *testing.T) {
	old := t.TempDir()
	open := func(dir string) blob.Store {
		s, err := file.New(dir)
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		return s
	}
	env := newTestEnv(t, open(old), testOptions)
	results := func() []*model.OutputResult { return []*model.OutputResult{keptOf("logs", [2]string{"a", "a log"})} }
	step := env.step(1, "logs")
	env.send(step, "a log")
	_, err := env.Publish(t.Context(), step, results())
	require.NoError(t, err)
	before, err := env.store.FileSetFile(env.output(step, "logs").SetID, "a")
	require.NoError(t, err)

	moveTo := func(blobs blob.Store) {
		service, err := New(env.store, env.store, blobs, testOptions)
		require.NoError(t, err)
		service.now = env.now
		env.Service, env.blobs = service, blobs
	}
	moveTo(directory(t))
	other := env.step(1, "logs")
	missing, err := env.Publish(t.Context(), other, results())
	require.NoError(t, err)
	assert.Equal(t, []string{sum("a log")}, missing)
	assert.Equal(t, 1, env.send(other, "a log"))
	_, err = env.Publish(t.Context(), other, results())
	require.NoError(t, err)
	now, err := env.store.FileSetFile(env.output(other, "logs").SetID, "a")
	require.NoError(t, err)
	assert.Equal(t, "a log", env.read(now))
	assert.EqualValues(t, 5, env.room.used, "of this one")
	_, err = env.Open(t.Context(), before)
	require.ErrorIs(t, err, ErrLost)

	moved := t.TempDir()
	require.NoError(t, os.CopyFS(moved, os.DirFS(old)))
	moveTo(open(moved))
	assert.Zero(t, env.send(env.step(1, "logs"), "a log"))
	assert.Equal(t, "a log", env.read(before))
}

// What expires while the server has another store is deleted once it has the
// first one again: until then its rows tell of it.
func TestSweepOfAnotherStore(t *testing.T) {
	first := directory(t)
	env := newTestEnv(t, first, testOptions)
	step := env.step(1, "logs")
	env.send(step, "a log")
	_, err := env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"a", "a log"})})
	require.NoError(t, err)
	sweepWith := func(blobs blob.Store) {
		service, err := New(env.store, env.store, blobs, testOptions)
		require.NoError(t, err)
		service.now = env.now
		require.NoError(t, service.Sweep(t.Context()))
	}
	env.at = env.at.Add(testOptions.Keep + abandonAfter)
	sweepWith(directory(t))
	assert.Equal(t, 1, env.objects())
	b, err := env.store.BlobGet(1)
	require.NoError(t, err)
	assert.Equal(t, model.BlobDead, b.State)
	sweepWith(first)
	assert.Zero(t, env.objects())
	_, err = env.store.BlobGet(1)
	require.ErrorIs(t, err, store_types.ErrRecordNotExist)
}

// waiting is a store whose objects come only once the context is done.
type waiting struct {
	blob.Store
	gets atomic.Int64
}

func (w *waiting) Get(ctx context.Context, _ string, _ blob.Range) (io.ReadCloser, blob.Info, error) {
	w.gets.Add(1)
	return io.NopCloser(readerFunc(func([]byte) (int, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	})), blob.Info{}, nil
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// A file is closed while a goroutine still reads it, as http.ServeContent has
// one for several ranges.
func TestCloseWhileItIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := new(waiting)
		f, err := (&Service{blobs: w}).Open(t.Context(), &model.StoredFile{Key: "k", Size: 10})
		require.NoError(t, err)
		read := make(chan error, 1)
		go func() {
			_, err := f.Read(make([]byte, 1))
			read <- err
		}()
		synctest.Wait()
		require.NoError(t, f.Err(), "it does not wait for the Read")
		require.NoError(t, f.Close())
		require.ErrorIs(t, <-read, context.Canceled)
		_, err = f.Seek(5, io.SeekStart)
		require.NoError(t, err)
		_, err = f.Read(make([]byte, 1))
		require.ErrorIs(t, err, os.ErrClosed)
		assert.EqualValues(t, 1, w.gets.Load(), "nothing is opened that nobody closes")
	})
}

func TestReadLinkOfAnotherStore(t *testing.T) {
	env := newTestEnv(t, bucket(t), testOptions)
	_, err := env.ReadLink(t.Context(), &model.StoredFile{Key: "outputs/none", StoreID: "other", Path: "a"})
	require.ErrorIs(t, err, ErrLost)
	_, err = env.blobs.Put(t.Context(), "outputs/one", strings.NewReader("1"), 1, blob.PutOptions{})
	require.NoError(t, err)
	assert.Equal(t, "1", env.read(&model.StoredFile{Key: "outputs/one", StoreID: "other", Path: "a", Size: 1}))
}

// A workflow handed out while the database was away has its outputs declared by
// the first call that asks for them.
func TestDeclaredLater(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	for name, first := range map[string]func(Step) error{
		"upload": func(step Step) error {
			_, err := env.Upload(t.Context(), step, []Content{contentOf("a")})
			return err
		},
		"publish": func(step Step) error {
			_, err := env.Publish(t.Context(), step, []*model.OutputResult{{Name: "logs", State: model.OutputEmpty}})
			return err
		},
	} {
		step := env.step(1)
		require.ErrorIs(t, first(step), ErrOver, name)
		step.Declared = func() ([]Declaration, error) { return nil, errors.New("away") }
		require.ErrorContains(t, first(step), "away", name)
		declared := []Declaration{{StepUUID: step.UUID, Name: "logs"}, {StepUUID: step.UUID, Name: "cores"}}
		step.Declared = func() ([]Declaration, error) { return declared, nil }
		require.NoError(t, first(step), name)
		assert.Equal(t, model.OutputPending, env.output(step, "cores").State)

		// as well when only what an agent that is not able to got was kept
		old := env.step(1)
		declared[0].StepUUID, declared[1].StepUUID = old.UUID, old.UUID
		require.NoError(t, env.Declare(old.Workflow, declared, false))
		require.ErrorIs(t, first(old), map[string]error{"upload": ErrOver, "publish": store_types.ErrOutputSettled}[name])
		old.Declared = step.Declared
		require.NoError(t, first(old), name)
	}
}

func TestReasonIsClean(t *testing.T) {
	assert.Equal(t, "no such file: a\tb\n", cleanReason("no \x00such\x1b file:\r a\tb\n\u0085"))
}

func TestMetrics(t *testing.T) {
	opts := testOptions
	opts.MaxTotal = 10
	env := newTestEnv(t, directory(t), opts)
	runner, err := jobs.New(env.store, jobs.Options{})
	require.NoError(t, err)
	registry := prometheus.NewRegistry()
	require.NoError(t, env.Register(runner, registry))
	var logged bytes.Buffer
	was := log.Logger
	log.Logger = zerolog.New(&logged)
	defer func() { log.Logger = was }()

	step := env.step(1, "a")
	env.send(step, "1234")
	_, err = env.Upload(t.Context(), step, []Content{{sum("x"), 4}})
	require.NoError(t, err)
	for range 3 {
		_, err = env.Upload(t.Context(), step, []Content{{sum("y"), 3}})
		require.ErrorIs(t, err, ErrRefused)
	}
	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`# HELP woodpecker_outputs_bytes What the files of steps take in the blob store, with those announced.
# TYPE woodpecker_outputs_bytes gauge
woodpecker_outputs_bytes 8
# HELP woodpecker_outputs_limit_bytes What the files of steps may take in all, 0 for no limit.
# TYPE woodpecker_outputs_limit_bytes gauge
woodpecker_outputs_limit_bytes 10
# HELP woodpecker_outputs_pending_bytes What of outputs_bytes was announced and is not known to be written.
# TYPE woodpecker_outputs_pending_bytes gauge
woodpecker_outputs_pending_bytes 4
`), "woodpecker_outputs_bytes", "woodpecker_outputs_limit_bytes", "woodpecker_outputs_pending_bytes"))
	assert.EqualValues(t, 3, testutil.ToFloat64(env.metrics.refused.WithLabelValues(refusedTotal)))
	assert.Equal(t, 1, strings.Count(logged.String(), "not kept for now"), "once: %s", logged.String())
	require.NoError(t, env.count(t.Context()))
	assert.NotContains(t, logged.String(), "again", "it was refused since the last count")
	require.NoError(t, env.count(t.Context()))
	assert.Contains(t, logged.String(), "there is room for the files of steps again")
}

func TestLate(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1, "logs")
	step.Workflow.State, step.Workflow.Finished = model.StatusKilled, env.at.Unix()
	env.at = env.at.Add(lateFor - time.Minute)
	env.send(step, "a")
	_, err := env.Publish(t.Context(), step, []*model.OutputResult{keptOf("logs", [2]string{"a", "a"})})
	require.NoError(t, err)

	env.at = env.at.Add(2 * time.Minute)
	_, err = env.Upload(t.Context(), step, []Content{contentOf("b")})
	require.ErrorIs(t, err, ErrOver)
	_, err = env.Publish(t.Context(), step, []*model.OutputResult{{Name: "logs", State: model.OutputEmpty}})
	require.ErrorIs(t, err, ErrOver)
}

func TestDeclare(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	step := env.step(1)
	require.NoError(t, env.Declare(step.Workflow, []Declaration{
		{StepUUID: step.UUID, Name: "a"},
		{StepUUID: step.UUID, Name: "b", When: "failure", Keep: time.Hour},
		{StepUUID: step.UUID, Name: "c", Keep: 1000 * 24 * time.Hour},
		{StepUUID: "of no step", Name: "d"},
	}, false))
	assert.EqualValues(t, 24*3600, env.output(step, "a").Keep)
	assert.EqualValues(t, 3600, env.output(step, "b").Keep)
	assert.EqualValues(t, 365*24*3600, env.output(step, "c").Keep)
	assert.Equal(t, "always", env.output(step, "a").When)
	assert.Equal(t, "failure", env.output(step, "b").When)
	assert.Equal(t, model.OutputFailed, env.output(step, "a").State)
	assert.Contains(t, env.output(step, "a").Reason, "version")
}

func TestSweep(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	shared, gone := env.step(1, "logs"), env.step(1, "logs", "more")
	env.send(gone, "both", "own")
	_, err := env.Publish(t.Context(), gone, []*model.OutputResult{keptOf("logs", [2]string{"1", "both"}, [2]string{"2", "own"})})
	require.NoError(t, err)
	env.send(gone, "nobody's")
	env.at = env.at.Add(time.Hour)
	_, err = env.Publish(t.Context(), shared, []*model.OutputResult{keptOf("logs", [2]string{"1", "both"})})
	require.NoError(t, err)
	require.NoError(t, env.Sweep(t.Context()))
	assert.Equal(t, 3, env.objects())

	env.at = env.at.Add(23*time.Hour + time.Minute)
	require.NoError(t, env.Sweep(t.Context()))
	assert.Equal(t, 1, env.objects(), "what nobody referred to for a day, and what expired")
	assert.EqualValues(t, 4, env.room.used)
	file, err := env.store.FileSetFile(env.output(shared, "logs").SetID, "1")
	require.NoError(t, err)
	assert.Equal(t, "both", env.read(file))

	env.at = env.at.Add(time.Hour)
	require.NoError(t, env.Sweep(t.Context()))
	assert.Zero(t, env.objects())
}

func TestSweepSettles(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	running, lost, recent, skipped := env.step(1, "o"), env.step(1, "o"), env.step(1, "o"), env.step(1, "o")
	end := func(step Step, ago time.Duration) {
		step.Workflow.State, step.Workflow.Finished = model.StatusKilled, env.at.Add(-ago).Unix()
		require.NoError(t, env.store.WorkflowUpdate(step.Workflow))
	}
	end(lost, lateFor+time.Minute)
	end(recent, lateFor-time.Minute)
	skipped.State = model.StatusSkipped
	require.NoError(t, env.store.StepUpdate(skipped.Step))
	require.NoError(t, env.Sweep(t.Context()))
	assert.Equal(t, model.OutputPending, env.output(running, "o").State)
	assert.Equal(t, model.OutputPending, env.output(recent, "o").State)
	assert.Equal(t, model.OutputFailed, env.output(lost, "o").State)
	assert.Contains(t, env.output(lost, "o").Reason, "did not send")
	assert.Contains(t, env.output(skipped, "o").Reason, "did not run")
}

func TestCheckPath(t *testing.T) {
	for _, p := range []string{"a", "a/b", "...", "a/..b", ".hidden", "a b/ä.log", strings.Repeat("x", MaxPath)} {
		assert.NoError(t, CheckPath(p), "%q", p)
	}
	for _, p := range []string{
		"", ".", "..", "/a", "../a", "a/../b", "a/./b", "a//b", "a/", `a\b`, "a\nb", "a\x00", "a\u0085", "a\xff", strings.Repeat("x", MaxPath+1),
	} {
		assert.ErrorIs(t, CheckPath(p), ErrInvalid, "%q", p)
	}
}

func TestDisposition(t *testing.T) {
	assert.Equal(t, `attachment; filename="a b.log"`, Disposition(&model.StoredFile{Path: "dir/a b.log"}))
	assert.Equal(t, `attachment; filename="a\"b"`, Disposition(&model.StoredFile{Path: `a"b`}))
	assert.Equal(t, `attachment; filename*=utf-8''%C3%A4`, Disposition(&model.StoredFile{Path: "ä"}))
}

func TestContentSeeks(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	_, err := env.blobs.Put(t.Context(), "outputs/k", strings.NewReader("0123456789"), 10, blob.PutOptions{})
	require.NoError(t, err)
	c, err := env.Open(t.Context(), &model.StoredFile{Key: "outputs/k", Size: 10})
	require.NoError(t, err)
	defer c.Close()
	end, err := c.Seek(0, io.SeekEnd)
	require.NoError(t, err)
	assert.EqualValues(t, 10, end)
	for _, at := range []int64{7, 0} {
		_, err = c.Seek(at, io.SeekStart)
		require.NoError(t, err)
		var b bytes.Buffer
		_, err = io.Copy(&b, c)
		require.NoError(t, err)
		assert.Equal(t, "0123456789"[at:], b.String())
	}
	_, err = c.Seek(-1, io.SeekStart)
	require.Error(t, err)
	require.NoError(t, c.Err())
	_, err = env.Open(t.Context(), &model.StoredFile{Key: "outputs/none", Size: 10})
	require.ErrorIs(t, err, ErrLost)
	require.NoError(t, env.blobs.Delete(t.Context(), "outputs/k"))
	_, err = c.Seek(5, io.SeekStart)
	require.NoError(t, err)
	_, err = c.Read(make([]byte, 1))
	require.ErrorIs(t, err, ErrLost)
	require.ErrorIs(t, c.Err(), ErrLost)
}

func TestOptionsCheck(t *testing.T) {
	require.NoError(t, testOptions.Check())
	for name, change := range map[string]func(*Options){
		"step": func(o *Options) { o.MaxStep = 0 }, "file": func(o *Options) { o.MaxFile = 0 }, "total": func(o *Options) { o.MaxTotal = -1 },
		"free": func(o *Options) { o.MinFree = -1 }, "files": func(o *Options) { o.MaxFiles = MaxFilesLimit + 1 },
		"keep": func(o *Options) { o.Keep = time.Minute }, "read": func(o *Options) { o.ReadTimeout = 0 },
	} {
		opts := testOptions
		change(&opts)
		assert.Error(t, opts.Check(), name)
	}
}
