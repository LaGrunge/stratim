// The web UI: install, lint, format, typecheck, test. And web-next, the new
// UI: typecheck, format, unit tests, build and its size budgets, and the
// Playwright tests of its pages (its Playwright speed budgets join CI in U4).
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

local onChange = { path: ci.config(std.thisFile) + ci.paths.web };
// Each step installs the packages itself and needs nothing of another: they run
// side by side, each in a folder of its own, and a restart runs only those that
// failed. An install takes seconds, less than to bring one's node_modules.
local alone = { depends_on: [], inputs: [], outputs: {} };
local install = 'pnpm install --frozen-lockfile';
local step(name, command) = ci.pnpmStep(name, 'web/', [install, command], alone { when: onChange });

local onChangeNext = { path: ci.config(std.thisFile) + ['web-next/**', 'cmd/server/testdata/api-v2.contract.json'] };
local next(name, command) = ci.pnpmStep(name, 'web-next/', [install, command], alone { when: onChangeNext });
// Every file of tests/ but these, so that a new one runs without a word here:
// budgets are timed, by perf-ui (perf.jsonnet), which fails by their measures
// only: a test without one belongs in another file.
local notInE2e = ['budgets'];
local e2eFiles = 'tests/(?!(%s)\\.)[^/]+\\.spec\\.ts$' % std.join('|', notInE2e);
local e2eParts = 5;

{
  when: [s.when.pull_request(), s.when.push(['release/*'])],

  steps: [
    step('lint', 'pnpm lint'),
    step('format-check', 'pnpm format:check'),
    step('typecheck', 'pnpm typecheck'),
    step('test', 'pnpm test'),
    next('next-typecheck', 'pnpm typecheck'),
    next('next-format-check', 'pnpm format:check'),
    next('next-test', 'pnpm test'),
    // the TS types of API v2 are generated from the server's contract; stale ones fail here
    next('next-gen-types-check', 'pnpm gen:types --check'),
    // builds, then checks the JS of every page and of each screen, the CSS and the fonts
    next('next-size', 'pnpm size'),
  ] + [
    // the tests of the pages in Chromium, those of a phone in WebKit and those
    // of its Back button in Firefox too, against a fixture build, in parts side
    // by side: e2e-part.sh deals the tests one by one, so that the parts stay
    // about as long with a new file or a browser that is slow
    s.step('next-e2e-%d' % part, ci.images.playwright, ci.pnpm([
      install,
      'pnpm build:fixtures',
      "scripts/e2e-part.sh %d %d '%s'" % [part, e2eParts, e2eFiles],
    ]), alone { directory: 'web-next/', when: onChangeNext })
    for part in std.range(1, e2eParts)
  ],
}
