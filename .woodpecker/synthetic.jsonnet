// Synthetic load (S0-3): workflows that load the CI the way real projects do,
// and a last one that checks how it coped against
// .woodpecker/synthetic/budgets.json. They run only on the nightly cron
// synthetic-check declares, which runs it and every workflow it depends on,
// or a manual run with TASK=synthetic, never on pushes or pull requests.
local ci = import 'ci.libsonnet';
local s = import 'stratim.libsonnet';

local load(steps) = s.workflow(steps, { labels: ci.small(), when: ci.synthetic, skip_clone: true });

// two identical workflows that hold an agent each for a minute: they must
// overlap, or the pool did not run them in parallel
local parallel = load([s.step('hold', ci.images.alpine, ['sleep 60'])]);

local workflows = {
  // one step writes a large log, as a sanitizer or MTR step does: 3 million
  // numbered lines of 100 bytes, 300 MB, all of which its log must hold
  'synthetic-logs': load([s.step('big-log', ci.images.alpine, [
    'awk -v n="$LINES" \'BEGIN { for (i = 1; i <= n; i++) printf "%09d synthetic log line padded to one hundred bytes ..........................................\\n", i }\'',
  ], { environment: { LINES: '3000000' } })]),

  // 10 000 tests reported as TeamCity service messages, some failed or ignored
  'synthetic-tests': load([s.step('service-messages', ci.images.alpine, [|||
    awk -v n="$TESTS" 'BEGIN {
      print "##teamcity[testSuiteStarted name=\x27synthetic\x27]"
      for (i = 1; i <= n; i++) {
        t = sprintf("synthetic.case_%05d", i)
        print "##teamcity[testStarted name=\x27" t "\x27]"
        if (i % 1000 == 0) print "##teamcity[testFailed name=\x27" t "\x27 message=\x27synthetic failure\x27]"
        else if (i % 997 == 0) print "##teamcity[testIgnored name=\x27" t "\x27 message=\x27synthetic skip\x27]"
        print "##teamcity[testFinished name=\x27" t "\x27 duration=\x27" (i % 50) "\x27]"
      }
      print "##teamcity[testSuiteFinished name=\x27synthetic\x27]"
    }'
  |||], { environment: { TESTS: '10000' } })]),

  'synthetic-parallel-a': parallel,
  'synthetic-parallel-b': parallel,

  // a step that hangs runs into its timeout, as a deadlocked test does. It
  // ignores SIGTERM (its shell is PID 1), so the backend kills it after its
  // stop grace. Its failure is ignored: it ends `timeout`, the next step runs
  // all the same, and the workflow and the outcome the finalizer is given
  // stay success; a workflow ended `timeout` would leave the whole pipeline
  // `timeout` every night. The finalizer prints that outcome for the check.
  // It waits for the parallel pair, whatever their outcome: the pool holds
  // four agents of one workflow each, and a fifth workflow taking one at
  // 03:00 could leave one of the pair queued and the overlap unmet; it ends
  // long before the big log does. Its kill budget counts on the docker
  // backend's stop grace, so it runs on docker agents only.
  'synthetic-timeout': load([
    s.step('hang', ci.images.alpine, ['sleep 600'], { timeout: '30s', failure: 'ignore' }),
    s.step('after', ci.images.alpine, ['echo the workflow went on']),
    s.step('report', ci.images.alpine, ['echo "STRATIM_PIPELINE_STATUS=$STRATIM_PIPELINE_STATUS"'], { on_finish: true }),
  ]) + {
    when: [w + s.when.status(['success', 'failure']) for w in ci.synthetic],
    depends_on: ['synthetic-parallel-a', 'synthetic-parallel-b'],
    labels: ci.small({ backend: 'docker' }),
  },

  // a step that goes quiet for longer than its stall_after, as a hung test
  // does, and then writes again: the server tells it stalled, and resumed.
  // It waits for the parallel pair, whatever their outcome, as the timeout
  // workflow does, not to take an agent from them.
  'synthetic-stall': load([
    s.step('quiet', ci.images.alpine, ['echo going quiet', 'sleep 100', 'echo back again'], { stall_after: '30s' }),
  ]) + {
    when: [w + s.when.status(['success', 'failure']) for w in ci.synthetic],
    depends_on: ['synthetic-parallel-a', 'synthetic-parallel-b'],
  },
};

workflows {
  // reads this very pipeline from the API once the others are done, whatever
  // their outcome, and fails when one of them broke a budget
  'synthetic-check': s.workflow([
    ci.goStep('check', [ci.goModules('./tools/synthetic-check'), 'go run ./tools/synthetic-check -budgets .woodpecker/synthetic/budgets.json'], {
      environment: {
        STRATIM_API_URL: { from_secret: 'stratim_api_url' },
        STRATIM_API_TOKEN: { from_secret: 'stratim_api_token' },
      },
    }),
  ], {
    labels: ci.small(),
    crons: { nightly: { schedule: '0 3 * * *' } },  // UTC
    // every outcome when.status knows: the check also reports workflows that
    // failed, and a missing or skipped one shows up as a broken budget
    when: [w + s.when.status(['success', 'failure']) for w in ci.synthetic],
    depends_on: std.objectFields(workflows),
  }),
}
