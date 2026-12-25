# Forges

## Supported features

| Feature                                                                                                                | [GitHub](20-github.md) | [Gitea](30-gitea.md) | [Forgejo](35-forgejo.md) | [Gitlab](40-gitlab.md) | [Bitbucket](50-bitbucket.md) | [Bitbucket Datacenter](60-bitbucket_datacenter.md) |
| ---------------------------------------------------------------------------------------------------------------------- | ---------------------- | -------------------- | ------------------------ | ---------------------- | ---------------------------- | -------------------------------------------------- |
| Event: Push                                                                                                            | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :white_check_mark:           | :white_check_mark:                                 |
| Event: Tag                                                                                                             | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :white_check_mark:           | :white_check_mark:                                 |
| Event: Pull-Request                                                                                                    | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :white_check_mark:           | :white_check_mark:                                 |
| Event: Release                                                                                                         | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :x:                          | :x:                                                |
| Event: Deploy¹                                                                                                         | :white_check_mark:     | :x:                  | :x:                      | :x:                    | :x:                          | :x:                                                |
| [Event: Pull-Request-Metadata](../../../20-usage/50-environment.md#pull_request_metadata-specific-event-reason-values) | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :x:                          | :x:                                                |
| [Multiple workflows](../../../20-usage/25-workflows.md)                                                                | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :white_check_mark:           | :white_check_mark:                                 |
| [when.path filter](../../../20-usage/20-workflow-syntax.md#path)                                                       | :white_check_mark:     | :white_check_mark:   | :white_check_mark:       | :white_check_mark:     | :white_check_mark:           | :white_check_mark:                                 |
| Webhooks missed while the server was away, delivered again²                                                            | :white_check_mark:     | :x:                  | :x:                      | :x:                    | :x:                          | :x:                                                |
| Webhook checked and put right⁴                                                                                         | :white_check_mark:     | :x:                  | :x:                      | :x:                    | :x:                          | :x:                                                |
| Status note in the commit status³                                                                                      | :white_check_mark:     | :x:                  | :x:                      | :x:                    | :x:                          | :x:                                                |

¹ The deployment event can be triggered for all forges from Woodpecker directly. However, only GitHub can trigger them using webhooks.

² The server keeps every webhook before it answers it and creates the pipeline after, so a webhook it answered is not lost when it stops, and one a forge delivers again (with the same delivery ID) creates one pipeline. A webhook sent while the server is away fails on the forge side. GitHub keeps such failed deliveries: when the server starts, and every 5 minutes, it asks GitHub to deliver again the ones first sent in the last hour that never reached it (see [`WEBHOOK_RECONCILE_INTERVAL`](../10-server.md#webhook_reconcile_interval)). This uses the token of the repository's owner, as activating the repository does. A push or pull request delivered again this way creates no pipeline if a later one of its branch or pull request was created meanwhile.

³ A workflow may carry a short note on its result, which the forge shows as the description of its commit status, cut to 140 characters on GitHub; a status the forge took is sent again when the note changes. The other forges show the usual description ("Pipeline failed"), and the server logs a warning once per forge.

⁴ Every hour the server compares each active repository with the forge: a repository that was renamed or transferred is followed, and a webhook that does not work is put right (see [`WEBHOOK_RECONCILE_INTERVAL`](../10-server.md#webhook_reconcile_interval)). A transferred repository takes the settings and secrets of its new organization; when the organization itself was renamed, which the server tells by its ID on the forge, it keeps them. When the server cannot tell whose the organization with the name of the new owner is, the repository stays as it is, makes no pipelines of its webhooks and shows what to do. On the other forges use "Repair repository" in the settings of the repository.

In addition to this, Woodpecker supports [addon forges](../100-addons.md) if the forge you are using does not meet the [Woodpecker requirements](../../../92-development/02-core-ideas.md#forges) or your setup is too specific to be included in the Woodpecker core.

## Multiple forges

:::danger
Support for connecting multiple forges is not finished yet and has to be considered experimental. Please do not use it in public or otherwise untrusted environments. See [known limitations](#known-limitations) below.
:::

Only **one** forge can be configured using environment variables. Enabling several forge drivers at once does not create several forges. All other forges have to be added by an admin under `Settings` -> `Server` -> `Forges` and exist in the database only. The forge from the environment is written back on every server start, so changing its driver replaces it instead of adding a new one.

### Restricting who can log in

[`WOODPECKER_ORGS`](../10-server.md#orgs) applies to all connected forges. In addition, each forge can carry its own list under `Settings` -> `Server` -> `Forges`, as `Organizations whose members may log in`. Members of an organization on that list may log in using that forge, on top of everyone allowed by `WOODPECKER_ORGS`. A forge without an own list only uses `WOODPECKER_ORGS`; if neither is set, organizations are not checked at all.

As organization names are only unique within a single forge, someone could create an organization with a name from `WOODPECKER_ORGS` on another connected forge to gain access. If you connected more than one forge, keep `WOODPECKER_ORGS` empty and configure the allowed organizations of each forge instead, including the one from the environment.

The forge configured through environment variables has no own environment setting for this, its list is edited in the admin UI like the one of any other forge. Only the options listed in its docs are written back on server start, the allowed organizations are kept.

Use the organization name, for GitLab the group's [`full_path`](https://docs.gitlab.com/api/groups/) like `my-group/my-subgroup`. Matching is case-insensitive and only happens while logging in.

Also see [security boundaries](../../../20-usage/17-security-boundaries.md#what-woodpecker-trusts-the-forge-with).

### Known limitations

- [`WOODPECKER_ADMIN`](../10-server.md#admin) is matched by login name only. A user with a matching login on **any** connected forge becomes an admin.
- Users are stored per forge, so the same person logging in through two forges gets two independent accounts.
