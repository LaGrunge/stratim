// Speed gates (S0-19, U4c): the server's budgets on MariaDB, a load of 50
// workflows of 200 steps, the Go microbenchmarks and the UI's page budgets,
// each compared with main where a measure has a base. Each workflow writes
// its section of one comment in the pull request (tools/perfreport): the
// gates fail their own steps, the report only tells.
//
// They run on pull requests that touch what they measure, each on its own
// so that they run in parallel, and nightly at the full scale (the big log of
// 300 MB), one after the other so that none measures another's load.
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

// report(section, dir): the measures of dir in the pull request's comment,
// whatever the gates said. A plugin built from main writes it: the token is
// given to its image alone, never to a step of the pull request's own code
// (scripts/build_images.sh builds it; without the token it only prints).
// The secret is for pull requests alone: the nightly runs print the
// measures with a step that has no token, as a step a run's event leaves
// out is not compiled and its secrets are not asked for
local reportStep(name, section, dir, event, settings={}) = {
  name: name,
  image: 'docker.io/lagrunge/stratim-perfreport:next',
  settings: { 'in': dir, section: section } + settings,
  when: { event: event, status: ['success', 'failure'] },
  failure: 'ignore',
};
local report(section, dir, depends_on) = [
  reportStep('report', section, dir, 'pull_request', { token: { from_secret: 'perf_github_token' } }) + { depends_on: depends_on },
  reportStep('report-nightly', section, dir, 'cron') + { depends_on: depends_on },
];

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
    ci.goStep('gates', [waitForMariadb, './scripts/perf-server.sh'], {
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
      waitForMariadb,
      "go test -tags 'test perf' ./e2e/perf/ -run '^TestPerfLoad$' -count=1 -timeout 30m -v",
    ], {
      environment: { STRATIM_E2E_DATASOURCE: mariadb, PERF_OUT: 'perf-out' },
      depends_on: ['dummy-web'],
    }),
  ] + report('load', 'perf-out', ['load']), server, '0 4 * * *', { services: [mariadbService] }),

  // the microbenchmarks of main and of the pull request, in turns on one
  // runner: more than 20 % slower and not noise fails
  'perf-bench': workflow([
    ci.goStep('bench', ['./scripts/perf-bench.sh'], { environment: { PERF_OUT: 'perf-out' } }),
  ] + report('bench', 'perf-out', ['bench']), ci.paths.go, '30 4 * * *'),

  // the page budgets of web-next, five runs of main's and of the pull
  // request's in turns: the medians against the budgets and against main
  'perf-ui': workflow([
    // the base, for the Playwright image, which has no git
    ci.goStep('base', ['git fetch --depth=1 origin main', 'git worktree add --detach perf-base FETCH_HEAD']),
    s.step('runs', ci.images.playwright, ci.pnpm(['./scripts/perf-ui.sh']), {
      environment: { PERF_OUT: 'perf-out', BASE_DIR: 'perf-base' },
      depends_on: ['base'],
    }),
    // -as-main: the speed of the agents varies (main's median at CPU ×4 was
    // 155 ms in one run, 175 ms in the next): a budget fails only what main
    // keeps within it, and the comparison with main the rest
    ci.goStep('gate', ['go run ./tools/perfreport ui -as-main -main perf-out/ui-runs/base -pr perf-out/ui-runs/pr -out perf-out'], {
      depends_on: ['runs'],
    }),
  ] + report('ui', 'perf-out', ['base', 'runs', 'gate']), ['web-next/**', 'cmd/server/testdata/api-v2.contract.json'], '0 5 * * *'),
}
