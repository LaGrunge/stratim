# Project settings

As the owner of a project in Woodpecker you can change project related settings via the web interface.

![project settings](./project-settings.png)

:::note
Woodpecker's permission handling is linked to the forge. A user on your forge that has admin access to the repo will also get admin permissions for the repository in Woodpecker and can then change the settings here.
:::

## Pipeline path

The path to the pipeline config file or folder. By default it is left empty which will use the following configuration resolution `.woodpecker/*.{yaml,yml}` -> `.woodpecker.yaml` -> `.woodpecker.yml`. If you set a custom path Woodpecker tries to load your configuration or fails if no configuration could be found at the specified location. To use a [multiple workflows](./25-workflows.md) with a custom path you have to change it to a folder path ending with a `/` like `.woodpecker/`.

## Repository hooks

Your Version-Control-System will notify Woodpecker about events via webhooks. If you want your pipeline to only run on specific webhooks, you can check them with this setting.

## Allow pull requests

Enables handling webhook's pull request event. If disabled, then pipeline won't run for pull requests.

## Allow deployments

Enables a pipeline to be started with the `deploy` event from a successful pipeline.

:::danger
Only activate this option if you trust all users who have push access to your repository.
Otherwise, these users will be able to steal secrets that are only available for `deploy` events.
:::

## Require approval for

To prevent malicious pipelines from extracting secrets or running harmful commands or to prevent accidental pipeline runs, you can require approval for an additional review process. Depending on the enabled option, a pipeline will be put on hold after creation and will only continue after approval. The default restrictive setting is `Approvals for forked repositories`.

Also see [security boundaries](./17-security-boundaries.md#approval-of-pipelines).

## Review before merge

Whether a pull request needs a review before it is merged: `required`, the default, or `not_required`. It changes what an open pull request is told to wait for, not what may be merged: that is for the rules of your forge.

With `not_required`, a green pull request nobody was asked to review waits for its author to merge it. One that somebody was asked to review waits for them as usual, and one a reviewer wants changes of waits for its author. When the forge still does not let it be merged, as a rule of the branch wants an approval, it is told as blocked, not as ready to merge.

An organization may set it for its repositories that do not set it themselves. Admins of each may change it, with the [CLI](../40-cli/10-installation.md) or the [API](./95-events-api.md#settings):

```bash
woodpecker-cli repo settings get acme/engine
woodpecker-cli repo settings set acme/engine review_before_merge=not_required
woodpecker-cli repo settings set acme/engine review_before_merge=inherit # as the organization has it, else the default
woodpecker-cli org settings set acme review_before_merge=not_required
```

A value that is not a word is given as JSON, with `:=`: `<setting>:=<json>`. `get` lists every setting the server tells, those a CLI older than the server does not know too.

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

You can change the visibility of your project by this setting. If a user has access to a project they can see all builds and their logs and artifacts. Settings, Secrets and Registries can only be accessed by owners.

- `Public` Every user can see your project without being logged in.
- `Internal` Only authenticated users of the Woodpecker instance can see this project.
- `Private` Only you and other owners of the repository can see this project.

## Timeout

After this timeout a pipeline has to finish or will be treated as timed out. A workflow can set a shorter [`timeout`](./20-workflow-syntax.md#timeout-1) of its own in its config; this one stays the ceiling.

## Cancel previous pipelines

By enabling this option for a pipeline event previous pipelines of the same event and context will be canceled before starting the newly triggered one. The context of a cron is its name and its branch: a run cancels those before it of the same cron, not of another one.

`push` stands for the branches other than the default one: a push to the default branch cancels nothing, so that each of its commits has a result. To have it cancel the previous pipelines there too, tick that below the events (`cancel_previous_default_branch` in the API). It saves agents, but pushes that come faster than a pipeline takes then cancel one another, and the branch may have no pipeline that ended for as long.
