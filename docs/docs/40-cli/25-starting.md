# Starting pipelines

```shell
woodpecker-cli pipeline create --branch main owner/name
woodpecker-cli pipeline start owner/name 345
woodpecker-cli pipeline start --failed owner/name last
woodpecker-cli pipeline deploy owner/name 345 production
```

`create` runs a branch, `start` runs a pipeline again, with `--failed` only [its failed workflows](../20-usage/25-workflows.md#restarting-failed-workflows), and `deploy` runs one as a deployment. A command exits with code 1 when nothing was started, and also when the pipeline was made but could not start, e.g. for an error in its configuration: its status is then `error`.

## When the answer is lost

Each of these commands makes an [`Idempotency-Key`](../20-usage/95-events-api.md#restarting-safely) of its own. When the connection drops before the answer came, the server cannot be reached, or a proxy answers 408, 502, 503 or 504, or no answer came within 3 minutes, the command sends the same request again with the same key, after 1, 2 and 4 seconds: if the first one did start a pipeline, the command answers with that one and no second is made. What it looks up before, such as the repository by its name, is asked for again after the same waits, or when no answer came within 30 seconds. At the longest, against a server that takes the request and never answers, the start gives up after 12 minutes. An answer that asks to wait longer than the next of these waits, as when the forge limits the calls, is told at once. Ctrl-C ends the command: nothing is sent after it.

When no answer came in the end, or Ctrl-C came before it, the command says that it is not known whether the pipeline started, and names the command that shows the newest pipelines. Look there before you start it again: started again, the command makes a new key, and so another pipeline. A server that was never reached started nothing, and the command tells the failure alone.

The Go client does the same in `PipelineCreate`, `PipelineStart`, `PipelineRestartFailed`, `PipelineRestart` and `Deploy`. The error is then a `StartUnknownError` with the key: given as `IdempotencyKey` within an hour, it makes the start safe to ask for once more.
