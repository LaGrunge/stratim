# Secrets

Woodpecker can store named variables in a central secret store.
These secrets can be securely passed on to individual pipeline steps using the keyword `from_secret`.

Secrets exist at three scopes, listed below from highest to lowest priority. When the same secret is defined at multiple scopes, the highest-priority value is used:

1. **Repository secrets**: Available for all pipelines of a repository.
1. **Organization secrets**: Available for all pipelines of an organization.
1. **Global secrets**: Can only be set by instance administrators.
   Global secrets are available for all pipelines of the **entire** Woodpecker instance and should therefore be used with caution.

In addition to the native integration of secrets, external providers of secrets can also be used by interacting with them directly within pipeline steps. Access to these providers can be configured with Woodpecker secrets, which enables the retrieval of secrets from the respective external sources.

:::warning
Woodpecker can mask secrets from its own secret store, but it cannot apply the same protection to external secrets. As a result, these external secrets can be exposed in the pipeline logs.
:::

## Usage

You can pass values to settings or environment variables from Woodpecker secrets using the `from_secret` syntax.

The following example passes a secret called `secret_token`, which is stored in an environment variable called `TOKEN_ENV`:

```diff
 steps:
   - name: 'step name'
     image: registry/repo/image:tag
     commands:
+      - echo "The secret is $TOKEN_ENV"
+    environment:
+      TOKEN_ENV:
+        from_secret: secret_token
```

The same syntax can be used to pass secrets to (plugin) settings.
A secret called `secret_token` is assigned to the setting `TOKEN`, which is then available in the plugin as the environment variable `PLUGIN_TOKEN` (see [plugins](./51-plugins/20-creating-plugins.md#settings) for details).
`PLUGIN_TOKEN` is then used internally by the plugin itself and taken into account during execution.

```diff
 steps:
   - name: 'step name'
     image: registry/repo/image:tag
+    settings:
+      TOKEN:
+        from_secret: secret_token
```

### Escape secrets

Please note that parameter expressions are preprocessed, i.e. they are evaluated before the pipeline starts.
If secrets are to be used in expressions, they must be properly escaped (with `$$`) to ensure correct processing.

```diff
 steps:
   - name: docker
     image: docker
     commands:
-      - echo ${TOKEN_ENV}
+      - echo $${TOKEN_ENV}
     environment:
       TOKEN_ENV:
         from_secret: secret_token
```

### Events filter

By default, secrets are not exposed to pull requests.
However, you can change this behavior by creating the secret and enabling the `pull_request` event type.
This can be configured either via the UI or via the CLI.

:::warning
Be careful when exposing secrets for pull requests.
If your repository is public and accepts pull requests from everyone, your secrets may be at risk.
Malicious actors could take advantage of this to expose your secrets or transfer them to an external location.
:::

Also see [security boundaries](./17-security-boundaries.md#secrets).

### Plugins filter

To prevent your secrets from being misused by malicious users, you can restrict a secret to a list of plugins.
If enabled, they are not available to any other plugins.
Plugins have the advantage that they cannot execute arbitrary commands and therefore cannot reveal secrets.

:::tip
If you specify a tag, the filter will take it into account.
However, if the same image appears several times in the list, the least privileged entry will take precedence.
For example, an image without a tag will allow all tags, even if it contains another entry with a tag attached.
:::

In the UI it is the field `Only for these images` of the secret.

## Which secrets hold

`woodpecker-cli repo secret ls --all <owner/name>` lists the secrets that hold in a repository, those of its organization and the server too, for who may push to it: where each is set, which others of the name it overrides, and the workflows whose steps ask for it. No value is shown.

The nearest secret of a name overrides the others whole: that of the repository, then of the organization, then of the server. If the repository has a `token` for pushes only, a step that asks for it on a pull request does not get the `TOKEN` of the organization: the pipeline ends in an error. Names are the same in upper and lower case, so one place cannot have both `token` and `TOKEN`. A secret or a registry cannot be named `.` or `..`. The address of a registry is a host, with its port if it has one, in lower case, with no scheme and no path.

[`GET /api/v2/repos/{repo_id}/secrets`](./95-events-api.md#secrets-and-registries) tells the same, and so does `ci_settings` of the [MCP server](./97-mcp.md).

Who asks is read from the configuration of each branch when a push, a cron or a manual run makes a pipeline, from all workflows and steps, whether they run or not. Pull requests do not count. That nobody is known to ask for a secret is not always certain, and is told so then:

- no pipeline of the default branch has read its configuration yet
- a [jsonnet](./26-jsonnet.md) configuration reads the variables of a run, and may have other workflows with others
- a step asks by a name made of variables, as `from_secret: key_${CI_COMMIT_BRANCH}`
- the configuration of a branch has errors
- a service gives the configuration, and may give each pipeline another
- there are more than 100 branches: of those built longest ago it is not kept who asks

A deleted branch does not count any more once the forge told of it, which GitHub does.

## CLI

In addition to the UI, secrets can also be managed using the CLI.

Create the secret with the default settings.
The secret is available for all images in your pipeline and for all `push`, `tag` and `deployment` events (not for `pull_request` events).

```bash
woodpecker-cli repo secret add \
  --repository octocat/hello-world \
  --name aws_access_key_id \
  --value <value>
```

Create the secret and limit it to a single image:

```diff
 woodpecker-cli secret add \
   --repository octocat/hello-world \
+  --image woodpeckerci/plugin-s3 \
   --name aws_access_key_id \
   --value <value>
```

Create the secret and limit it to a set of images:

```diff
 woodpecker-cli repo secret add \
   --repository octocat/hello-world \
+  --image woodpeckerci/plugin-s3 \
+  --image woodpeckerci/plugin-docker-buildx \
   --name aws_access_key_id \
   --value <value>
```

Create the secret and enable it for multiple hook events:

```diff
 woodpecker-cli repo secret add \
   --repository octocat/hello-world \
   --image woodpeckerci/plugin-s3 \
+  --event pull_request \
+  --event push \
+  --event tag \
   --name aws_access_key_id \
   --value <value>
```

Secrets can be loaded from a file using the syntax `@`.
This method is recommended for loading secrets from a file, as it ensures that line breaks are preserved (this is important for SSH keys, for example):

```diff
  woodpecker-cli repo secret add \
    --repository octocat/hello-world \
    --name ssh_key \
+   --value @/root/ssh/id_rsa
```
