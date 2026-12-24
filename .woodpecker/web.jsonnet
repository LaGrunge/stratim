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
// Every file of tests/ but these, so that a new one runs without a word here:
// budgets are timed, by perf-ui (perf.jsonnet), which fails by their measures
// only: a test without one belongs in another file.
local notInE2e = ['budgets'];
local e2eFiles = 'tests/(?!(%s)\\.)[^/]+\\.spec\\.ts$' % std.join('|', notInE2e);
local e2eParts = 5;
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
    next('next-size', ['pnpm size'], afterNextInstall),
  ] + [
    // the tests of the pages in Chromium, those of a phone in WebKit and those
    // of its Back button in Firefox too, against a fixture build, in parts side
    // by side: e2e-part.sh deals the tests one by one, so that the parts stay
    // about as long with a new file or a browser that is slow. Each part has its
    // own install in a copy of web-next: the node_modules of the steps above are
    // for musl (alpine), this image is glibc, and they run meanwhile.
    // They need nothing of the install above. They wait for it as the steps
    // beside them do, for a step begins when all that could begin before it
    // have ended: begun at once, they would hold those back to their own end
    s.step('next-e2e-%d' % part, ci.images.playwright, ci.pnpm([
      'mkdir -p /tmp/e2e',
      'tar -c --exclude=./node_modules --exclude=./tsconfig.tsbuildinfo --exclude=./dist --exclude=./dist-fixtures --exclude=./test-results . | tar -x -C /tmp/e2e',
      'cd /tmp/e2e',
      'pnpm install --frozen-lockfile',
      'pnpm build:fixtures',
      "scripts/e2e-part.sh %d %d '%s'" % [part, e2eParts, e2eFiles],
    ]), { directory: 'web-next/', when: onChangeNext } + afterNextInstall)
    for part in std.range(1, e2eParts)
  ],
}
