// What Stratim's own workflows share. The first part is helpers any project
// could keep; the second is this project's data.
// cspell:words GOPROXY
local s = import 'stratim.libsonnet';
local secrets = import 'secrets.libsonnet';

local images = {
  golang: 'docker.io/golang:1.27',
  node: 'docker.io/node:26-alpine',
  alpine: 'docker.io/alpine:3.24',
  xgo: 'docker.io/techknowlogick/xgo:go-1.27.x',
  trivy: 'docker.io/woodpeckerci/plugin-trivy:1.6.1',
  golangciLint: 'golangci/golangci-lint:v2.15.0',
  // the browsers of web-next's page tests: the exact @playwright/test of
  // web-next/pnpm-lock.yaml, else Playwright finds no browsers it can drive
  playwright: 'mcr.microsoft.com/playwright:v1.65.1-noble',
};

{
  // ---- helpers ----

  // config(file) is what a workflow's path filter needs to re-run it when
  // its config changes: the config itself (pass std.thisFile) and this
  // library and what it imports. So any change here re-runs every workflow
  // that filters on paths; the price of sharing it.
  config(file):: [file, '.woodpecker/ci.libsonnet', '.woodpecker/secrets.libsonnet'],

  // ordered(byName, order) lists steps (or services) given by name, in
  // order: jsonnet writes an object's fields sorted, and the order of steps
  // is part of a workflow.
  ordered(byName, order):: [{ name: name } + byName[name] for name in order],

  // pnpm(commands) installs pnpm, then runs commands.
  pnpm(commands):: [
    'npx get-pnpm',
    "export PNPM_HOME='/root/.local/share/pnpm'",
    'export PATH="$PNPM_HOME/bin:$PATH"',
  ] + commands,

  // retry(command) is a command that downloads, run again when it fails. A
  // workflow that uses it and filters on paths has retryScript among them.
  retry(command):: './' + self.retryScript + ' ' + command,
  retryScript:: '.woodpecker/retry.sh',

  // goModules(packages, tags) downloads the modules of packages, for a step
  // that has no vendor directory: what it then runs is run once.
  goModules(packages, tags='test'):: self.retry("go list -deps -test -tags '" + tags + "' " + packages + ' >/dev/null'),

  // withGo(step) is a step that runs go. A module the proxy does not give, for
  // any reason ("|"; after a "," only when it has none), comes from its own
  // repository: go.sum tells the two are the same.
  withGo(step):: step { environment: { GOPROXY: 'https://proxy.golang.org|direct' } + std.get(step, 'environment', {}) },

  // small(more) are the labels of a workflow for the pool of small machines: one
  // that is short, or never the last a pull request waits for.
  small(more={}):: { size: 'small', platform: 'linux/amd64' } + more,

  // alone is a step that needs only the checkout: it runs beside all others.
  alone:: { depends_on: [], inputs: [], outputs: {} },

  // kept(path) is an output for the steps of the same workflow, kept as long
  // as somebody may restart it.
  kept(path):: { path: path, when: 'success', keep: '3d' },

  // prepare(commands, dirs) is the step that has the modules, and dirs that
  // commands made, for every step that runs go: prepared(step). In one
  // archive, for they are 13 000 files; of the same bytes whenever they are the
  // same files, so that it is not sent and stored again.
  prepare(commands=[], dirs=[]):: self.withGo(self.alone {
    name: 'prepare',
    image: images.golang,
    commands: [$.retry('go mod vendor')] + commands + [$.pack($.prepareArchive, ['vendor'] + dirs)],
    outputs: { deps: $.kept($.prepareArchive) },
  }),
  prepareArchive:: 'deps.tgz',
  pack(archive, dirs):: "tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner --use-compress-program='gzip -1n' -cf %s %s" % [archive, std.join(' ', dirs)],

  // prepared(step) is step after prepare, with what that made in place; its
  // inputs are those it names, and that.
  prepared(step):: { outputs: {} } + step + {
    commands: ['tar -xzf %s && rm %s' % [$.prepareArchive, $.prepareArchive]] + step.commands,
    inputs: ['prepare/deps'] + std.get(step, 'inputs', []),
  },

  // goStep and pnpmStep are steps in this project's Go and node images;
  // extra adds any other step keys.
  goStep(name, commands, extra={}):: self.withGo(s.step(name, images.golang, commands, extra)),
  pnpmStep(name, dir, commands, extra={}):: s.step(name, images.node, self.pnpm(commands), { directory: dir } + extra),

  // secretStep(step, withSecret, secret, events, otherName) is step on the
  // events its workflow runs on (events), as the secret allows: step +
  // withSecret (what reads the secret) on those the secret is given to
  // (secrets.libsonnet), and step alone, named otherName, on the others.
  // A step is compiled only on the events its when matches: on the others
  // the secret is not asked for, and the pipeline is not refused.
  secretStep(step, withSecret, secret, events, otherName)::
    local allowed = secrets[secret];
    local on = [e for e in events if std.member(allowed.events, e)];
    local off = [e for e in events if !std.member(allowed.events, e)];
    local when = std.get(step, 'when', {});
    local whenOn(evs) = { when: [w + { event: evs } for w in (if std.isArray(when) then when else [when])] };
    local images = std.get(allowed, 'images', []);
    assert images == [] || std.length([i for i in images if step.image == i || std.startsWith(step.image, i + ':')]) > 0 :
      'secret %s is not given to the image %s' % [secret, step.image];
    (if on == [] then [] else [step + withSecret + whenOn(on)]) +
    (if off == [] then [] else [step + { name: otherName } + whenOn(off)]),

  // ---- this project ----

  images:: images,

  paths:: {
    // Go code and what builds or checks it
    go: ['.golangci.yaml', '**/*.go', 'go.*', 'pipeline/schema/**', 'cmd/server/testdata/**', 'Makefile', 'codecov.yaml'],
    web: ['web/**', 'server/api/**'],
    docs: ['docs/**', 'cli/**', 'cmd/cli/**', 'server/api/**'],
    images: ['web/**', 'web-next/**', 'server/api/**', '**/*.go', 'go.*', 'pipeline/schema/**', 'docker/**'],
  },

  // synthetic: the triggers of the synthetic workflows (see synthetic.jsonnet)
  // synthetic-check/nightly is the cron synthetic-check declares; the event
  // and cron here keep the workflows off pushes and the settings' crons
  synthetic:: [s.when.cron('synthetic-check/nightly'), s.when.manual('synthetic')],
}
