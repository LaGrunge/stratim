# Cron

To configure cron jobs you need at least push access to the repository. A workflow can also declare its own crons in its config: see [Crons in the config](#crons-in-the-config).

## Add a new cron job

1. To create a new cron job adjust your pipeline config(s) and add the event filter to all steps you would like to run by the cron job:

   ```diff
    steps:
      - name: sync_locales
        image: weblate_sync
        settings:
          url: example.com
          token:
            from_secret: weblate_token
   +    when:
   +      event: cron
   +      cron: "name of the cron job" # if you only want to execute this step by a specific cron job
   ```

2. Open the crons of the repository and press "New cron". Say when it runs in words, or as a cron expression: each follows the other. Beside the fields the form tells the next five runs, which workflows the cron starts and why the others are left out. A cron that would start nothing yet can be saved all the same.

   The supported schedule syntax can be found at <https://pkg.go.dev/github.com/gdgvda/cron#hdr-CRON_Expression_Format>. If you need general understanding of the cron syntax <https://it-tools.tech/crontab-generator> is a good place to start and experiment.

   Examples: `@every 5m`, `@daily`, `30 * * * *` ...

A cron without a branch runs on the default one, whichever that is at the time.

## One workflow

A cron runs every workflow whose `when` lets it. One with a workflow set runs that one and those it depends on, whatever their `when` says about the event, ref, branch, cron, changed paths or `evaluate`, as a [cron of the config](#crons-in-the-config) does. Empty, it runs all again.

```bash
woodpecker-cli repo cron add --name nightly --schedule '0 3 * * *' --timezone Europe/Berlin --workflow test owner/name
woodpecker-cli repo cron update --id 3 --workflow '' --branch '' owner/name
```

`update` changes what is given and leaves the rest; an empty `--branch` is the default one again. `--variable key=value` sets a variable and `--remove-variable key` removes it, and the others stay.

## Before saving one

`woodpecker-cli repo cron preview` takes the same flags, and `--id` for a change of a cron there is. It tells the next runs, whether a run cancels the last one that still goes on, the runs the timezone skips or has twice as its clocks change, what the cron would start on the newest commit now, why the other workflows are left out, and what is wrong with it: whether that keeps the cron from being saved, or only from starting. It works that out as the start of a cron does, and stores nothing. `POST /api/v2/repos/{repo_id}/crons/preview` tells [the same](./95-events-api.md#crons), and so does `ci_crons` of the [MCP server](./97-mcp.md) for a cron there is.

## When a cron cannot start

A run that cannot start when it is due, as the forge does not answer, is tried again after 1, 2, 4 and 8 minutes, then every 15 minutes. That goes on for two hours, or until the next run of the cron is due, whichever comes first. A server that was down when runs of a cron were due starts one of them once it is back, however many they were. However often it is tried, a run has one pipeline.

A server that stops while it starts a run, as when it is updated, tries it again once it is back, within the same two hours. After them the run is given up and told as missed.

Until a run of the cron starts again, `GET /api/v2/heads` tells with the cron, as `missed`, when the run was due, why it could not start and when it is tried again:

| `code`      | Why                                                                                                   | Tried again |
| ----------- | ----------------------------------------------------------------------------------------------------- | ----------- |
| `forge`     | the forge does not answer, or with an error                                                           | yes         |
| `token`     | the forge refuses the access token of the user the repository was enabled by: that user logs in again | yes         |
| `branch`    | the forge has no such branch, or the token may not read it                                            | yes         |
| `repo`      | the forge has no such repository, or the token may not read it                                        | yes         |
| `owner`     | the user the repository was enabled by is gone: repair the repository in its settings                 | yes         |
| `store`     | the database fails                                                                                    | yes         |
| `no_config` | the branch has no config, or the token may not read it                                                | no          |
| `filtered`  | no workflow can run on this cron: the `when` of each, or of all its steps, leaves it out              | no          |
| `schedule`  | the schedule gives no next time                                                                       | each hour   |
| `stopped`   | the server stopped before it could start it, and came back after the two hours                        | no          |
| `late`      | the server has not started it, more than 5 minutes after it was due                                   | -           |

If the start fails only once the pipeline is made, as when the forge does not give its config, the pipeline is there and ends with an error that says so: restart it.

`GET /api/v2/repos/state` counts such crons as `crons_missed`, and `ci_main` of the [MCP server](./97-mcp.md) tells of them. A cron that is off owes no run and is never missed.

A run nothing of which is to run because of an `evaluate` is not missed: another time it may run.

Running the cron by hand takes the place of a run that waits to be tried again. Disabling the cron or the repository, renaming the cron or changing its schedule or timezone drops that run; a new branch is used by the next try. A repository enabled again runs its crons at their next times, not for those that passed while it was disabled.

A time of day that a timezone skips as its clocks go forward has no run that day, and one that it has twice as they go back has two: `30 2 * * *` in `Europe/Berlin`, say. UTC has neither.

## Crons in the config

A workflow can declare the crons that run it, under `crons`, by name. Such a cron runs this workflow, and the workflows it depends on, on the default branch, whatever their `when` says about the event, ref, branch, cron, changed paths or `evaluate`. Their `when: status` and `when: matrix` still hold, and so does the `when` of their steps.

`crons` only adds a way to run the workflow: its `when` still decides which other events run it. A workflow that should run only on its crons keeps them out with `when: event: cron`. A workflow without `when` runs on every push, pull request and tag too.

```yaml
crons:
  nightly:
    schedule: 0 3 * * * # the syntax above
    timezone: Europe/Berlin # UTC if left out
    variables: # as a manual run's: parameters read them
      TIER: full

when:
  event: cron # only on crons, not on pushes

depends_on: [build]

steps:
  - name: test
    image: golang
    commands:
      - ./test.sh --tier ${TIER}
```

The server reads them from the config of a push to the default branch when its pipeline is created, or approved where pushes need approval. It creates the crons declared, updates those changed and deletes those gone. A push whose commit is no longer the head of the default branch changes nothing, as long as the forge can tell the head; and neither does a push whose config was overtaken by a newer push's. A push with no config at all, or skipped with `[skip ci]`, changes none: to delete a workflow's crons, remove them from its `crons`. Do so before deleting the config: crons left behind can then only be disabled in the settings.

Such a cron is named `<workflow>/<name>` (`test/nightly`), and both are letters, digits, `.`, `_` and `-`: that is the name `when: cron` sees, so a step that only runs on it says `when: {cron: test/nightly}`. It is marked "from the config" in the repository settings. There it can be run and enabled or disabled, nothing else: change or remove it in the config, so that renaming it in the settings cannot break the schedule. A cron disabled in the settings stays disabled when its config changes, unless its workflow is renamed: then it is a new cron.

Crons are read once the config parses: a config that does not parse changes none. Nor does one whose crons cannot all be read, cannot run (`0 0 30 2 *`) or declare one name twice: the pipeline shows a warning saying why. A push that runs no workflow leaves no pipeline to show it on, and the warning goes to the server's log. Cron jobs created in the settings are left alone. A name given to one in the settings cannot contain `/`; one named so before keeps its name, but to keep it apart from the config's, rename it.

To move a cron job from the settings into the config: declare it in its workflow, push to the default branch, check that it shows "from the config", then delete the old one in the settings. Until then both run. A cron of the settings without a workflow set runs every workflow whose `when` it matches, a cron of the config one workflow and those it depends on: if it ran several, declare it in a workflow that depends on all of them.
