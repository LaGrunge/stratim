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
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.woodpecker-ci.org/woodpecker/v3/server/blob"
	"go.woodpecker-ci.org/woodpecker/v3/server/blob/file"
	blob_s3 "go.woodpecker-ci.org/woodpecker/v3/server/blob/s3"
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
	return Step{Step: step, Workflow: workflow, Scope: model.BlobScope{RepoID: repoID}}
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
		r := env.Content(env.t.Context(), stored)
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
	step := env.step(1, "logs")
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

	require.ErrorIs(t, env.Put(t.Context(), step, uploads[0].BlobID, strings.NewReader("secret")), ErrInvalid, "a blob of another repo")
	other.Scope.AnyRepo = true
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

	// one more than there may be at a time waits
	for range putsAtOnce {
		env.puts <- struct{}{}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, env.Put(ctx, step, uploads[0].BlobID, strings.NewReader("two")), context.DeadlineExceeded)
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
		return model.OutputFile{Path: path, SHA256: big.SHA256, Size: big.Size}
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
	require.ErrorIs(t, err, store_types.ErrRecordNotExist, "not declared")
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
	step := env.step(1, "logs")
	assert.Empty(t, env.Limits().Refused)
	env.send(step, "12345678")
	_, err := env.Upload(t.Context(), step, []Content{contentOf("abc")})
	require.ErrorIs(t, err, ErrRefused)
	assert.Zero(t, env.send(step, "12345678"), "what is there takes no room")
	env.send(step, "ab")
	assert.Empty(t, env.Limits().Refused, "full, not over it")
	env.used.Add(1)
	assert.Contains(t, env.Limits().Refused, "they may take")
	env.count(t.Context())
	assert.EqualValues(t, 10, env.used.Load())

	opts = testOptions
	opts.MinFree = 1 << 60
	assert.Contains(t, newTestEnv(t, directory(t), opts).Limits().Refused, "has to have")
	assert.Equal(t, "no disk", newTestEnv(t, blob.Unusable(errors.New("no disk")), testOptions).Limits().Refused)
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
		{StepUUID: step.UUID, Name: "b", Keep: time.Hour},
		{StepUUID: step.UUID, Name: "c", Keep: 1000 * 24 * time.Hour},
		{StepUUID: "of no step", Name: "d"},
	}, false))
	assert.EqualValues(t, 24*3600, env.output(step, "a").Keep)
	assert.EqualValues(t, 3600, env.output(step, "b").Keep)
	assert.EqualValues(t, 365*24*3600, env.output(step, "c").Keep)
	assert.Equal(t, model.OutputFailed, env.output(step, "a").State)
	assert.Contains(t, env.output(step, "a").Reason, "version")
}

func TestSweep(t *testing.T) {
	env := newTestEnv(t, directory(t), testOptions)
	shared, gone := env.step(1, "logs"), env.step(1, "logs")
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
	assert.EqualValues(t, 4, env.used.Load())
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
	c := env.Content(t.Context(), &model.StoredFile{Key: "outputs/k", Size: 10})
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
