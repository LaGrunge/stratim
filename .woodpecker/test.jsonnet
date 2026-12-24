// Go tests: unit, e2e on the dummy backend and on MariaDB, datastores, fuzz.
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

local paths = ci.config(std.thisFile) + [ci.retryScript] + ci.paths.go;
local onChange = [{ path: paths }];  // any event the workflow runs on
// what the blob store is made of, and what writes by its links
local onBlobs = [{ path: ci.config(std.thisFile) + ['server/blob/**', 'server/outputs/**', 'server/logchunk/**', 'server/logseal/**', 'server/services/log/**', 'server/jobs/**', 'server/store/datastore/log_object.go', 'agent/outputs/**', 'pipeline/snapshot/**', 'e2e/**', 'go.*'] }];
local onPullRequest = [s.when.pull_request() + { path: paths }];
local waitForMariadb = "timeout 120 bash -c 'until (exec 3<>/dev/tcp/mariadb/3306) 2>/dev/null; do sleep 1; done'";
local waitForS3 = "timeout 120 bash -c 'until (exec 3<>/dev/tcp/s3/7070) 2>/dev/null; do sleep 1; done'";

// The scenarios that mostly wait, for a server that is away or a step that
// takes its time, by how their names start: in a job of their own beside the
// one that runs all but them.
local waitingTests = '^(' + std.join('|', [
  'TestServerAwayDuringStep',
  'TestWebhookWhileServerAway',
  'TestServerRestartKeepsWorkflowOlderThanRetryTimeout',
  'TestAgentWaitsThroughRestart',
  'TestRestartFailedWhileRunning',
  'TestStepStalled',
]) + ')';

local goStep(commands, extra={}) = ci.withGo({ image: ci.images.golang, commands: commands } + extra);
local afterVendor = { depends_on: ['vendor'] };

{
  when: [s.when.pull_request(), s.when.push('${CI_REPO_DEFAULT_BRANCH}') + { path: paths }],

  steps: ci.ordered({
    vendor: goStep([ci.retry('go mod vendor')], { when: { path: paths + ['.woodpecker/**'] } }),

    'lint-pipeline': goStep([
      'go run go.woodpecker-ci.org/woodpecker/v3/cmd/cli lint',
      // builds .woodpecker/ as the server would, for every event
      'go test ./tools/ciconfig/',
    ], afterVendor {
      environment: {
        WOODPECKER_DISABLE_UPDATE_CHECK: true,
        WOODPECKER_LINT_STRICT: true,
        WOODPECKER_PLUGINS_PRIVILEGED: 'docker.io/woodpeckerci/plugin-docker-buildx',
      },
      when: [s.when.pull_request() + { path: ['.woodpecker/**'] }],
    }),

    // the Go build embeds web/dist and web-next/dist; the tests need no UI
    'dummy-web': goStep([
      'mkdir -p web/dist/ web-next/dist/',
      'echo "test" > web/dist/index.html',
      'echo "test" > web-next/dist/index.html',
    ], { when: onChange }),

    lint: ci.withGo(afterVendor { image: ci.images.golangciLint, commands: ['make lint'], when: onPullRequest }),

    // in a copy: the steps beside it read the file it writes; --force: a repeated
    // step finds the registration of a copy that is gone
    'check-openapi': goStep([
      'git worktree add --force --quiet --detach /tmp/openapi HEAD',
      'ln -s "$PWD/vendor" /tmp/openapi/vendor',
      'cd /tmp/openapi',
      'make generate-openapi',
      'DIFF=$(git diff | head)',
      '[ -n "$DIFF" ] && { echo "openapi not up to date, exec make generate-openapi and commit"; exit 1; } || true',
    ], afterVendor { when: onPullRequest }),

    'lint-license-header': goStep([
      ci.retry('make install-addlicense'),  // cspell:words addlicense
      // plugins/clone and plugins/s3 started as Drone plugins and carry their
      // own Apache-2.0 LICENSE; a "Woodpecker Authors" header would misstate
      // who holds the copyright.
      "bash -c 'shopt -s globstar; addlicense -check -ignore \"vendor/**\" -ignore cmd/server/openapi/docs.go -ignore \"plugins/clone/**\" -ignore \"plugins/s3/**\" **/*.go'",
    ], { when: onPullRequest }),

    test: goStep(['make test-agent', 'make test-server', 'make test-cli', 'make test-lib', 'make test-autoscaler'], afterVendor { when: onChange }),

    // every case of the rules, of which test, with the race detector and the
    // coverage, tries a sample
    'test-pull-rules': goStep(['go test -timeout 300s -tags test ./server/pulls'], afterVendor { when: onChange }),

    'test-e2e': goStep(['make test-e2e'], afterVendor {
      environment: { E2E_FLAGS: '-skip ' + waitingTests },
      when: onChange,
    }),

    'test-e2e-waiting': goStep(['make test-e2e E2E_COVERAGE_FILE=e2e-waiting-coverage.out'], afterVendor {
      environment: { E2E_FLAGS: '-run ' + waitingTests },
      when: onChange,
    }),

    // The same scenarios on MariaDB. Every scenario recreates its database, so
    // each job that shares the service has its own (e2e_test, e2e_waiting_test,
    // test of the mariadb job): they run at the same time.
    'test-e2e-mariadb': goStep([
      waitForMariadb,
      'make test-e2e E2E_TIMEOUT=900s E2E_COVERAGE_FILE=e2e-mariadb-coverage.out',
    ], afterVendor {
      environment: {
        STRATIM_E2E_DATASOURCE: 'root@tcp(mariadb:3306)/e2e_test?parseTime=true',
        E2E_FLAGS: '-skip ' + waitingTests,
      },
      when: onChange,  // same conditions as the mariadb service it needs
    }),

    // The server stays away for the minutes a deploy or a database restart
    // take here (see TestServerAwayDuringStep), not the seconds of test-e2e.
    'test-e2e-mariadb-waiting': goStep([
      waitForMariadb,
      'make test-e2e E2E_TIMEOUT=600s E2E_COVERAGE_FILE=e2e-mariadb-waiting-coverage.out',
    ], afterVendor {
      environment: {
        STRATIM_E2E_DATASOURCE: 'root@tcp(mariadb:3306)/e2e_waiting_test?parseTime=true',
        STRATIM_E2E_SERVER_AWAY: '3m',
        STRATIM_E2E_HOOK_AWAY: '60s',
        E2E_FLAGS: '-run ' + waitingTests,
      },
      when: onChange,
    }),

    'test-fuzz': goStep(['make fuzz'], afterVendor { environment: { FUZZ_TIME: '2s' }, when: onChange }),

    // Stratim runs on MariaDB only; sqlite and postgres stay informational
    // until their drivers are removed in phase 1.
    sqlite: goStep(['make test-server-datastore'], afterVendor {
      environment: { WOODPECKER_DATABASE_DRIVER: 'sqlite3' },
      when: onChange,
      failure: 'ignore',
    }),

    postgres: goStep(['make test-server-datastore'], afterVendor {
      environment: {
        WOODPECKER_DATABASE_DRIVER: 'postgres',
        WOODPECKER_DATABASE_DATASOURCE: 'host=postgres user=postgres dbname=postgres sslmode=disable',  // cspell:disable-line
      },
      when: onPullRequest,
      failure: 'ignore',
    }),

    // MariaDB is the database Stratim runs on, so unlike postgres it is
    // tested on pushes to main too; codecov depends on it.
    mariadb: goStep([
      // the image restarts its server once after initializing the data
      // directory, with networking off until then
      waitForMariadb,
      'make test-server-datastore-coverage',
      // the fixture generator runs only by hand; keep it compiling
      "go vet -tags 'test fixturegen' ./server/store/datastore/migration/",
    ], afterVendor {
      environment: {
        WOODPECKER_DATABASE_DRIVER: 'mysql',
        // database name distinct from test-e2e-mariadb's, see there
        WOODPECKER_DATABASE_DATASOURCE: 'root@tcp(mariadb:3306)/test?parseTime=true',
      },
      when: onChange,
    }),

    // the blob store on a service that speaks S3, and on a disk that is full:
    // the 64 MiB a container has as /dev/shm
    'test-blob-s3': goStep([
      waitForS3,
      'go test -race -timeout 240s -tags test ./server/blob/... ./server/outputs/... ./server/logseal',
      // apart: it fills the same disk
      'go test -race -timeout 60s -tags test ./server/services/log/file',
      // agents that write by links, and logs that are sealed
      "go test -race -timeout 300s -tags test -run '^(TestOutputs|TestLogSealed)' ./e2e/scenarios/",
    ], afterVendor {
      environment: {
        STRATIM_TEST_S3_ENDPOINT: 'http://s3:7070',
        STRATIM_TEST_SMALL_DIR: '/dev/shm',
        AWS_ACCESS_KEY_ID: 'test',
        AWS_SECRET_ACCESS_KEY: 'test-secret',
      },
      when: onBlobs,
    }),

    codecov: {
      depends_on: ['test', 'mariadb', 'test-e2e', 'test-e2e-waiting', 'test-e2e-mariadb', 'test-e2e-mariadb-waiting'],
      pull: true,
      image: 'docker.io/woodpeckerci/plugin-codecov:2.3.3',
      settings: {
        files: [
          'agent-coverage.out',
          'cli-coverage.out',
          'coverage.out',
          'server-coverage.out',
          'datastore-coverage.out',
          'e2e-coverage.out',
          'e2e-waiting-coverage.out',
          'e2e-mariadb-coverage.out',
          'e2e-mariadb-waiting-coverage.out',
        ],
        token: { from_secret: 'codecov_token' },
      },
      when: onChange,
      failure: 'ignore',
    },
  }, [
    'vendor', 'lint-pipeline', 'dummy-web', 'lint', 'check-openapi', 'lint-license-header', 'test', 'test-pull-rules',
    'test-e2e', 'test-e2e-waiting', 'test-e2e-mariadb', 'test-e2e-mariadb-waiting', 'test-fuzz', 'sqlite', 'postgres',
    'mariadb', 'test-blob-s3', 'codecov',
  ]),

  services: ci.ordered({
    postgres: {
      image: 'docker.io/postgres:18',
      ports: ['5432'],
      environment: { POSTGRES_USER: 'postgres', POSTGRES_HOST_AUTH_METHOD: 'trust' },
      when: onPullRequest,
    },
    mariadb: {
      image: 'docker.io/mariadb:13.0',
      ports: ['3306'],
      // its data is gone with the workflow: nothing waits for a disk
      entrypoint: ['docker-entrypoint.sh', 'mariadbd', '--innodb-flush-log-at-trx-commit=0', '--debug-no-sync=ON'],
      environment: { MARIADB_DATABASE: 'test', MARIADB_ALLOW_EMPTY_ROOT_PASSWORD: 'yes' },
      when: onChange,
    },
    s3: {
      image: 'docker.io/versity/versitygw:v1.12.0',
      ports: ['7070'],
      environment: { ROOT_ACCESS_KEY: 'test', ROOT_SECRET_KEY: 'test-secret', VGW_BACKEND: 'posix', VGW_BACKEND_ARG: '/srv' },
      when: onBlobs,
    },
  }, ['postgres', 'mariadb', 's3']),
}
