// Speed gates (S0-19, U4c): the server's budgets on MariaDB, a load of 50
// workflows of 200 steps, the Go microbenchmarks and the UI's page budgets,
// each compared with main where a measure has a base. Each workflow writes
// its section of one comment in the pull request (tools/perfreport): the
// gates fail their own steps, the report only tells.
//
// They run on pull requests that touch what they measure, each on its own
// so that they run in parallel, and nightly at the full scale (the big log of
// 300 MB), one after the other so that none measures another's load.
//
// At night (U4e) the microbenchmarks and the page budgets are compared not
// with main, the very commit measured, but with two bases measured in the
// same run (scripts/perf-bases.sh): the last green night a week old or
// older, from the Stratim API, gated as a pull request is (20 %), and the
// anchor, scripts/perf-anchor, twice as wide (40 %). A drift of merges each
// within the pull request's gate fails the night, naming the measure and
// the base. The server's gates have one run a side and budgets only: they
// stay absolute at night.
// cspell:words GOMODCACHE
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

local mariadb = 'root@tcp(mariadb:3306)/perf_test?parseTime=true';
local waitForMariadb = "timeout 120 bash -c 'until (exec 3<>/dev/tcp/mariadb/3306) 2>/dev/null; do sleep 1; done'";
local base = ci.config(std.thisFile) + ['scripts/perf-*.sh', 'tools/perfreport/**'];

// onPull(paths): a pull request that changes one of paths, or the gates
local onPull(paths) = [s.when.pull_request() + { path: base + paths }];

// the dist directories the server embeds; the gates need no UI
local dummyWeb = ci.goStep('dummy-web', [
  'mkdir -p web/dist/ web-next/dist/',
  'echo "test" > web/dist/index.html',
  'echo "test" > web-next/dist/index.html',
]);

// what a gate runs, built before it: this downloads its modules, and is run
// again when that fails; the gate itself never is
local buildGates = ci.retry("go test -tags 'test perf' -run '^$' ./e2e/perf/");

// downloadModules(packages): the modules of packages, for a step whose script
// builds other trees of the repository too
local downloadModules(packages) = ci.retry('go list -deps -test -tags test ' + packages + ' >/dev/null');

// withModules(commands): commands of a step that is not the only one of its
// workflow to run go: they share the modules, downloaded once
local withModules(commands) = ['export GOMODCACHE="$CI_WORKSPACE/.go-mod"'] + commands;

// report(section, dir, depends_on): the measures of dir in the pull
// request's comment, whatever the gates said. A plugin built from main
// writes it: the token is given to its image alone, never to a step of the
// pull request's own code (scripts/build_images.sh builds it; without the
// token it only prints). The token is for pull requests alone: on the
// nightly cron the step is report-nightly, without it, and only prints
local report(section, dir, depends_on) = ci.secretStep({
  name: 'report',
  image: 'docker.io/lagrunge/stratim-perfreport:next',
  settings: { 'in': dir, section: section },
  when: { status: ['success', 'failure'] },
  failure: 'ignore',
  depends_on: depends_on,
}, { settings+: { token: { from_secret: 'perf_github_token' } } }, 'perf_github_token', ['pull_request', 'cron'], 'report-nightly');

// nightly(step, cron): step, and at night step-nightly with the bases of a
// night (PERF_NIGHT): the weekly one is read from the Stratim API, whose
// secrets are given to crons only, and to this step alone
local nightly(step, cron) = ci.secretStep(step, {
  name: step.name + '-nightly',
  environment+: {
    PERF_NIGHT: '1',
    PERF_CRON: cron,
    STRATIM_API_URL: { from_secret: 'stratim_api_url' },
    STRATIM_API_TOKEN: { from_secret: 'stratim_api_token' },
  },
}, 'stratim_api_url', ['pull_request', 'cron'], step.name);

// after(name): depends on the step name, of a pull request or of the night
local after(name) = [{ name: name, optional: true }, { name: name + '-nightly', optional: true }];

local mariadbService = {
  name: 'mariadb',
  image: 'docker.io/mariadb:13.0',
  ports: ['3306'],
  environment: { MARIADB_DATABASE: 'perf_test', MARIADB_ALLOW_EMPTY_ROOT_PASSWORD: 'yes' },
};

// workflow(steps, paths, cron, extra): on pull requests changing paths, and
// on its nightly cron at the time given (UTC)
local workflow(steps, paths, cron, extra={}) = s.workflow(steps, {
  when: onPull(paths),
  crons: { nightly: { schedule: cron, variables: { PERF_SCALE: 'full' } } },
} + extra);

local server = [
  'server/**', 'cmd/server/**', 'pipeline/**', 'e2e/**', 'go.*',
];

{
  // the budgets of API v2 over a store of 10 000 pipelines, and the start
  // and migrations of a server on a store main filled
  'perf-server': workflow([
    dummyWeb,
    ci.goStep('gates', [buildGates, waitForMariadb, './scripts/perf-server.sh'], {
      environment: { STRATIM_E2E_DATASOURCE: mariadb, PERF_OUT: 'perf-out', PERF_SCALE: '${PERF_SCALE}' },
      depends_on: ['dummy-web'],
    }),
  ] + report('server', 'perf-out', ['gates']), ci.paths.go, '30 3 * * *', { services: [mariadbService] }),

  // 50 workflows of 200 steps, 200 streams of every event, 20 waits and the
  // lists polled: their p95, memory, and no stream reset. At the PR scale
  // nightly too (no PERF_SCALE): the big log of 300 MB is the gates' to read,
  // not a load's
  'perf-load': workflow([
    dummyWeb,
    ci.goStep('load', [
      buildGates,
      waitForMariadb,
      "go test -tags 'test perf' ./e2e/perf/ -run '^TestPerfLoad$' -count=1 -timeout 30m -v",
    ], {
      environment: { STRATIM_E2E_DATASOURCE: mariadb, PERF_OUT: 'perf-out' },
      depends_on: ['dummy-web'],
    }),
  ] + report('load', 'perf-out', ['load']), server, '0 4 * * *', { services: [mariadbService] }),

  // the microbenchmarks of main and of the pull request, in turns on one
  // runner: more than 20 % slower and not noise fails; at night those of
  // the bases of the night
  'perf-bench': workflow(
    // the bases apart: the benchmarks never see the API's secrets
    nightly(ci.goStep('base', withModules([downloadModules('./tools/perfreport/ ./server/... ./pipeline/frontend/...'), './scripts/perf-bases.sh perf-bases'])), 'perf-bench/nightly') + [
      ci.goStep('bench', withModules(['./scripts/perf-bench.sh']), {
        environment: { PERF_OUT: 'perf-out', BASES_DIR: 'perf-bases' },
        depends_on: after('base'),
      }),
    ] + report('bench', 'perf-out', after('base') + ['bench']),
    ci.paths.go,
    '30 4 * * *'
  ),

  // the page budgets of web-next, five runs of main's and of the pull
  // request's in turns: the medians against the budgets and against main;
  // at night those of the bases of the night
  'perf-ui': workflow(
    // the bases, for the Playwright image, which has no git
    nightly(ci.goStep('base', withModules([downloadModules('./tools/perfreport/'), './scripts/perf-bases.sh perf-bases'])), 'perf-ui/nightly') + [
      s.step('runs', ci.images.playwright, ci.pnpm(['./scripts/perf-ui.sh']), {
        environment: { PERF_OUT: 'perf-out', BASES_DIR: 'perf-bases' },
        depends_on: after('base'),
      }),
      // -as-main: the speed of the agents varies (main's median at CPU ×4 was
      // 155 ms in one run, 175 ms in the next): a budget fails only what the
      // base keeps within it, and the comparison with the base the rest
      ci.goStep('gate', withModules(['go run ./tools/perfreport ui -as-main -runs perf-out/ui-runs -out perf-out']), {
        depends_on: ['runs'],
      }),
    ] + report('ui', 'perf-out', after('base') + ['runs', 'gate']),
    ['web-next/**', 'cmd/server/testdata/api-v2.contract.json'],
    '0 5 * * *'
  ),

  // the anchor of the nights, moved by a pull request: a commit of main
  'perf-anchor': s.workflow([
    ci.goStep('anchor', ['./scripts/perf-anchor-check.sh']),
  ], { when: [s.when.pull_request() + { path: ['scripts/perf-anchor', 'scripts/perf-anchor-check.sh', 'scripts/perf-git.sh'] }] }),
}
