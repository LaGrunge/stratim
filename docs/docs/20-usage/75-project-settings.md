# Project settings

As the owner of a project in Woodpecker you can change project related settings via the web interface.

![project settings](./project-settings.png)

:::note
Woodpecker's permission handling is linked to the forge. A user on your forge that has admin access to the repo will also get admin permissions for the repository in Woodpecker and can then change the settings here.
:::

## Where a setting is set

A setting is set for one repository or, for all repositories of an organization that do not set it themselves, for the organization. What neither sets is as the server has it: a change of its [defaults](../30-administration/10-configuration/10-server.md#default_approval_mode) holds at once for everybody who did not set it. Admins of the repository or of the organization change settings on this page, with the [CLI](../40-cli/10-installation.md) or with the [API](./95-events-api.md#settings):

```bash
woodpecker-cli repo settings get acme/engine
woodpecker-cli repo settings set acme/engine timeout_minutes=90 accept.deployments=true
woodpecker-cli repo settings set acme/engine timeout_minutes=inherit # as the organization has it, else the server
woodpecker-cli org settings set acme approval.required_for=pull_requests
```

`get` lists the value of each setting and where it comes from. A list is given as JSON, with `:=`: `'approval.never_for:=["renovate-bot"]'`; so is a text that is a number, `true` or `false`. No value is the empty text, as `config_file=`.

A change can be tried first, and made only if nobody changed something meanwhile:

```bash
woodpecker-cli repo settings set --dry-run acme/engine timeout_minutes=90 # what would change, and the version that holds
woodpecker-cli repo settings set --if-version 9657a53e88f7ad83 acme/engine timeout_minutes=90
```

Who changed a setting, a secret, a registry or a cron, when, and what it was before, is kept, and told by the [API](./95-events-api.md#who-changed-what) to those who may see it.

| Setting                          | Of the organization too | Values                                                                                                  |
| -------------------------------- | ----------------------- | ------------------------------------------------------------------------------------------------------- |
| `review_before_merge`            | yes                     | [Review before merge](#review-before-merge)                                                             |
| `trackers`                       | yes                     | [Trackers](#trackers)                                                                                   |
| `timeout_minutes`                | yes                     | [Timeout](#timeout)                                                                                     |
| `config_file`                    | no                      | [Pipeline path](#pipeline-path)                                                                         |
| `accept.pull_requests`           | yes                     | `true` or `false`: [Allow pull requests](#allow-pull-requests)                                          |
| `accept.deployments`             | no                      | `true` or `false`: [Allow deployments](#allow-deployments)                                              |
| `cancel_previous.events`         | yes                     | A list of events: [Cancel previous pipelines](#cancel-previous-pipelines)                               |
| `cancel_previous.default_branch` | yes                     | `true` or `false`: [Cancel previous pipelines](#cancel-previous-pipelines)                              |
| `visibility`                     | no                      | `public`, `internal` or `private`: [Project visibility](#project-visibility)                            |
| `approval.required_for`          | yes                     | `none`, `forks`, `pull_requests` or `all_events`: [Require approval for](#require-approval-for)         |
| `approval.never_for`             | yes                     | A list of logins whose pipelines never wait for an approval                                             |
| `trusted.network`                | no                      | `true` or `false`, by admins of the server: [Trusted](#trusted)                                         |
| `trusted.volumes`                | no                      | `true` or `false`, by admins of the server: [Trusted](#trusted)                                         |
| `trusted.security`               | no                      | `true` or `false`, by admins of the server: [Trusted](#trusted)                                         |
| `git_credentials.images`         | yes                     | A list of images: [Custom trusted clone plugins](#custom-trusted-clone-plugins)                         |
| `extensions.config.url`          | no                      | An address, or empty for none: [Configuration extension](./72-extensions/40-configuration-extension.md) |
| `extensions.config.only`         | no                      | `true` or `false`: whether the service alone gives the configuration                                    |
| `extensions.config.netrc`        | no                      | `true` or `false`: whether the service is sent the Git login                                            |
| `extensions.registry.url`        | no                      | An address, or empty for none: [Registry extension](./72-extensions/50-registry-extension.md)           |
| `extensions.registry.netrc`      | no                      | `true` or `false`: whether the service is sent the Git login                                            |
| `extensions.secrets.url`         | no                      | An address, or empty for none: [Secret extension](./72-extensions/55-secret-extension.md)               |
| `extensions.secrets.netrc`       | no                      | `true` or `false`: whether the service is sent the Git login                                            |

## Pipeline path

The path to the pipeline config file or folder. By default it is left empty which will use the following configuration resolution `.woodpecker/*.{yaml,yml}` -> `.woodpecker.yaml` -> `.woodpecker.yml`. If you set a custom path Woodpecker tries to load your configuration or fails if no configuration could be found at the specified location. To use a [multiple workflows](./25-workflows.md) with a custom path you have to change it to a folder path ending with a `/` like `.woodpecker/`.

## Repository hooks

Your Version-Control-System will notify Woodpecker about events via webhooks. If you want your pipeline to only run on specific webhooks, you can check them with this setting.

## Allow pull requests

Enables handling webhook's pull request event. If disabled, then pipeline won't run for pull requests.

## Allow deployments

Enables a pipeline to be started with the `deployment` event from a successful pipeline, by those who may push. In the UI it is **Deploy…** in the menu of the pipeline: it asks for the target and tells which workflows will run before anything starts. A pipeline of a fork cannot be deployed. The restart of a deployment needs this option too, also of one that the forge made.

:::danger
Only activate this option if you trust all users who have push access to your repository.
Otherwise, these users will be able to steal secrets that are only available for `deploy` events.
:::

## Require approval for

To prevent malicious pipelines from extracting secrets or running harmful commands or to prevent accidental pipeline runs, you can require approval for an additional review process. Depending on the enabled option, a pipeline will be put on hold after creation and will only continue after approval. The default restrictive setting is `Approvals for forked repositories`.

The page of such a pipeline tells why it waits, as the setting was when the pipeline was made, and has the changes and the buttons **Approve and run** and **Decline** for everybody who may push to the repository. Others see who can. The changes shown are those of the commit that will run, and once its pull request has a newer one it can only be declined. Once somebody decided, or the pipeline was canceled, a second answer is refused and told what became of it. Where a newer pipeline of the same pull request or branch [cancels the previous ones](#cancel-previous-pipelines), only the newest can be approved. A restart of one that was declined, or canceled while it waited, waits again.

Also see [security boundaries](./17-security-boundaries.md#approval-of-pipelines).

## Review before merge

Whether a pull request needs a review before it is merged: `required`, the default, or `not_required`. It changes what an open pull request is told to wait for, not what may be merged: that is for the rules of your forge.

With `not_required`, a green pull request nobody was asked to review waits for its author to merge it. One that somebody was asked to review waits for them as usual, and one a reviewer wants changes of waits for its author. When the forge still does not let it be merged, as a rule of the branch wants an approval, it is told as blocked, not as ready to merge.

In the UI it is under Settings: a pick holds at once, and can be undone.

```bash
woodpecker-cli repo settings set acme/engine review_before_merge=not_required
```

## Trackers

Where the tickets are that titles and branches name. With the address of a tracker for the prefix of its keys, every place that tells a pull request or a pipeline links its tickets: the lists of pull requests, Team, the pages of a pull request and of a pipeline, and the answers to agents. In the UI they are under Settings, Pull requests, Task links: the address of any ticket is enough there, its key gives the prefix. With the CLI:

```bash
woodpecker-cli repo settings set acme/engine 'trackers:={"ABC": {"url": "https://jira.example.com/browse/{key}"}}'
woodpecker-cli org settings set acme 'trackers:={"DOC": {"url": "https://github.com/acme/docs/issues/{number}"}}'
woodpecker-cli repo settings set acme/engine 'trackers:={"DOC": {"off": true}}' # not the one of the organization
woodpecker-cli repo settings set acme/engine 'trackers:={"DOC": null}'          # as the organization has it again
```

`{key}` stands for the whole key, `ABC-12`, and `{number}` for its number, `12`; the address is an `http` or `https` one of at most 512 characters, with one of them after the host. A prefix is of 2 to 10 capitals and digits, a capital first, and there are 50 at most in one place. Trackers are changed one by one: those not named in a change stay.

In a title a key counts in capitals only, as `fix-2` in a sentence is not a ticket; in the name of a branch in any case, as in `feat/abc-12-sort`. It has to stand alone: `XABC-12` names no ticket of `ABC`, nor does what goes on with more digits, as a date or a version: `fix-2026-12-23`, `fix-5.1.2`. Only links are made: the tracker is asked nothing, nor is it known whether there is such a ticket.

## Trusted

If you set your project to trusted, a pipeline step and by this the underlying containers gets access to escalated capabilities like mounting volumes.

:::note

Only server admins can set this option. If you are not a server admin this option won't be shown in your project settings.

:::

Also see [security boundaries](./17-security-boundaries.md#trusted-repositories).

## Custom trusted clone plugins

During the clone process, Git credentials (e.g., for private repositories) may be required.
These credentials are provided via [`netrc`](https://everything.curl.dev/usingcurl/netrc.html).

These credentials are injected only into trusted plugins specified in the environment variable `WOODPECKER_PLUGINS_TRUSTED_CLONE` (an instance-wide Woodpecker server setting) or declared in this repository-level setting.

With these credentials, it’s possible to perform any Git operations, including pushing changes back to the repo.
To prevent unauthorized access or misuse, a plugin allowlist is required, either on the instance level or the repository level.
Without an explicit allowlist, a malicious contributor could exploit a custom clone plugin in a Pull Request to reveal or transfer these credentials during the clone step.

:::info
This setting does not affect subsequent steps, nor does it allow direct pushes to the repository.
To enable pushing changes, you can inject Git credentials as a secret or use a dedicated plugin, such as [appleboy/drone-git-push](https://woodpecker-ci.org/plugins/git-push).
:::

Also see [security boundaries](./17-security-boundaries.md#git-credentials).

## Project visibility

You can change the visibility of your project by this setting. Until somebody sets it, a project is seen as its repository is on the forge, and follows it when that changes. If a user has access to a project they can see all builds and their logs and artifacts. Settings, Secrets and Registries can only be accessed by owners.

- `Public` Every user can see your project without being logged in.
- `Internal` Only authenticated users of the Woodpecker instance can see this project.
- `Private` Only you and other owners of the repository can see this project.

## Timeout

After this timeout a pipeline has to finish or will be treated as timed out. A workflow can set a shorter [`timeout`](./20-workflow-syntax.md#timeout-1) of its own in its config; this one stays the ceiling.

## Cancel previous pipelines

By enabling this option for a pipeline event previous pipelines of the same event and context will be canceled before starting the newly triggered one. The context of a cron is its name and its branch: a run cancels those before it of the same cron, not of another one. The context of a pipeline started by hand is its branch and the workflow picked for it: one of another branch or of other workflows runs on. Its variables do not count: a run of the same workflow with other variables is canceled. A restart of an older pipeline of a pull request runs an older commit again: it cancels no pipeline of a newer one.

`push` stands for the branches other than the default one: a push to the default branch cancels nothing, so that each of its commits has a result. To have it cancel the previous pipelines there too, tick that below the events (`cancel_previous_default_branch` in the API). It saves agents, but pushes that come faster than a pipeline takes then cancel one another, and the branch may have no pipeline that ended for as long.
