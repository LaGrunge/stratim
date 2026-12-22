// The web UI: install, lint, format, typecheck, test. And web-next, the new
// UI: typecheck, format, unit tests, build and its size budgets, and the
// Playwright tests of its pages (its Playwright speed budgets join CI in U4).
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

local onChange = { path: ci.config(std.thisFile) + ci.paths.web };
local step(name, commands, extra={}) = ci.pnpmStep(name, 'web/', commands, { when: onChange } + extra);
local afterInstall = { depends_on: ['install-dependencies'] };

local onChangeNext = { path: ci.config(std.thisFile) + ['web-next/**', 'cmd/server/testdata/api-v2.contract.json'] };
local next(name, commands, extra={}) = ci.pnpmStep(name, 'web-next/', commands, { when: onChangeNext } + extra);
local afterNextInstall = { depends_on: ['next-install-dependencies'] };

{
  when: [s.when.pull_request(), s.when.push(['release/*'])],

  steps: [
    step('install-dependencies', ['pnpm install --frozen-lockfile']),
    step('lint', ['pnpm lint'], afterInstall),
    step('format-check', ['pnpm format:check'], afterInstall),
    step('typecheck', ['pnpm typecheck'], afterInstall),
    step('test', ['pnpm test'], {
      // wait for format-check, else test artifacts are falsely detected as wrong
      depends_on: ['install-dependencies', 'format-check'],
    }),
    next('next-install-dependencies', ['pnpm install --frozen-lockfile']),
    next('next-typecheck', ['pnpm typecheck'], afterNextInstall),
    next('next-format-check', ['pnpm format:check'], afterNextInstall),
    next('next-test', ['pnpm test'], afterNextInstall),
    // the TS types of API v2 are generated from the server's contract; stale ones fail here
    next('next-gen-types-check', ['pnpm gen:types --check'], afterNextInstall),
    // builds, then checks the JS of every page and of each screen, the CSS and the fonts
    next('next-size', ['pnpm size'], { depends_on: ['next-install-dependencies', 'next-format-check'] }),
    // the tests of the pipeline page, Actions, the pull requests, Main and Stats
    // in Chromium, against a fixture build. Its own install in a copy of
    // web-next: the node_modules of the steps above are for musl (alpine),
    // this image is glibc, and they run meanwhile
    s.step('next-e2e', ci.images.playwright, ci.pnpm([
      'mkdir -p /tmp/e2e',
      'tar -c --exclude=./node_modules --exclude=./dist --exclude=./dist-fixtures --exclude=./test-results . | tar -x -C /tmp/e2e',
      'cd /tmp/e2e',
      'pnpm install --frozen-lockfile',
      'pnpm build:fixtures',
      'pnpm exec playwright test tests/pipeline.spec.ts tests/u3.spec.ts tests/pulls.spec.ts tests/u2b.spec.ts tests/errors.spec.ts tests/stats.spec.ts tests/flakes.spec.ts',
    ]), { directory: 'web-next/', when: onChangeNext, depends_on: [] }),
  ],
}
