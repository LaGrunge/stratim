// The secrets of this repository that are given to some events, and to
// some plugin images, only: for each, the events (and, if any, the images)
// the server gives it to. A secret not listed here is given to every event.
//
// It mirrors the secrets of the repository in the private deploy repository
// (stratim-deploy/terraform/stratim-repo.tf) and changes together with it:
// ci.secretStep builds steps from it, and tools/ciconfig builds every
// workflow and cron with these restrictions, as the server would.
{
  // the speed comment of a pull request (perf.jsonnet's report)
  perf_github_token: {
    events: ['pull_request'],
    images: ['docker.io/lagrunge/stratim-perfreport'],
  },
  // the API that synthetic-check reads the nightly pipeline from
  stratim_api_url: { events: ['cron', 'manual'] },
  stratim_api_token: { events: ['cron', 'manual'] },
}
