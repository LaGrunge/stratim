# Configuration

## First steps

Connect the CLI to your server with `woodpecker-cli setup`. It opens the Woodpecker UI in your browser, where you confirm the login, and saves the server and your token as a context. If the machine has no browser, pass the personal access token from the **CLI & API** page of your user settings with `--token`. `woodpecker-cli info` then shows the user you are logged in as:

```shell
woodpecker-cli setup --server https://ci.example.test
woodpecker-cli info
```

To work with more than one server, run `woodpecker-cli setup --context <name>` once per server and switch between them with [`woodpecker-cli context use`](./90-reference.md#context-ctx).

Shell completion is available for bash, zsh, fish and PowerShell. To enable it for bash, add this line to your `.bashrc`:

```shell
source <(woodpecker-cli completion bash)
```

Run `woodpecker-cli completion --help` for the other shells.

## Configuration storage

woodpecker-cli stores named contexts in a `contexts.json` file under the user's configuration directory. `XDG_CONFIG_HOME` overrides the base directory. The default paths are:

| Platform                     | Path                                                     |
| ---------------------------- | -------------------------------------------------------- |
| Linux and other Unix systems | `~/.config/woodpecker/contexts.json`                     |
| macOS                        | `~/Library/Application Support/woodpecker/contexts.json` |
| Windows                      | `C:\Users\<user>\AppData\Local\woodpecker\contexts.json` |

The file records the selected context and its non-secret connection settings:

```json
{
  "current_context": "production",
  "contexts": {
    "production": {
      "name": "production",
      "server_url": "https://ci.example.test",
      "log_level": "info"
    }
  }
}
```

`current_context` must name an entry in `contexts`. The `woodpecker-cli context use` command changes that selection. Authentication tokens are never written to this JSON file; they are stored in the operating system's keyring and looked up by server URL.

## Legacy configuration

:::warning
Legacy `config.json` support will be removed in the next major release. Run `woodpecker-cli setup` to switch to contexts.
:::

If no usable current context can be loaded, woodpecker-cli falls back to the legacy `config.json` file in the same configuration directory. `--config` or `WOODPECKER_CONFIG` selects a different legacy file. The legacy JSON accepts `server_url` and `log_level`; its token is also read from the operating system's keyring, not from JSON.

## Server and token

The server and the token always come from one place, so that a token is never sent to a server it was not given for. The first place that has either of them is taken, and it must have both:

| Place                    | Server              | Token                                       |
| ------------------------ | ------------------- | ------------------------------------------- |
| Command-line flags       | `--server`          | `--token`, or `--token-file`                |
| Stratim variables        | `STRATIM_SERVER`    | `STRATIM_TOKEN`, or `STRATIM_TOKEN_FILE`    |
| Woodpecker variables     | `WOODPECKER_SERVER` | `WOODPECKER_TOKEN`                          |
| Stored context or legacy | `server_url`        | the keyring                                 |

A server from one place and a token from another, e.g. `STRATIM_SERVER` with `WOODPECKER_TOKEN`, or `--server` alone with the token of the stored context, is refused with `the server and the token come from different places`, naming where each came from. A token and a token file in the same place are refused too. `woodpecker-cli mcp` takes them the same way. `woodpecker-cli setup` does too, the server also from its argument, but never from the stored context it writes: a server given without a token gets the token from the server's web UI, a token without its server is refused, and the server it saves must pass the HTTPS rule below.

`--token-file` and `STRATIM_TOKEN_FILE` name a file that holds the token, surrounding whitespace ignored. It must be yours and readable by you only (`chmod 600`): a file the group or others may read, or of another user, is refused, as is a token of more than one line. A symlink is followed, and the file it points to is checked. On Windows the mode and owner are not checked, as Go reports every file there as mode 666: keep the file in your profile, where its ACL gives it to you only. With `STRATIM_SERVER` and `STRATIM_TOKEN_FILE`, a script or an agent runs the CLI without the token in its environment or command line:

```shell
install -m 600 /dev/null ~/.config/stratim-token   # then write the token into it
export STRATIM_SERVER=https://ci.example.test STRATIM_TOKEN_FILE=~/.config/stratim-token
woodpecker-cli info
```

For an agent, give a [bot token](../20-usage/96-bot-tokens.md) with the `read` scope, limited to the repositories it works on.

`--log-level` and `WOODPECKER_LOG_LEVEL` take precedence over the log level of the stored context. The `--config` flag and `WOODPECKER_CONFIG` only choose the legacy configuration file; they do not replace or select a context.

## HTTPS

The server address must be `https://`, unless the server is on the same machine (`localhost`, `127.0.0.0/8` or `::1`): the token would otherwise cross the network in the clear. `STRATIM_INSECURE_HTTP=1` allows an `http://` address elsewhere, e.g. on a private test network. `--skip-verify` (`WOODPECKER_SKIP_VERIFY`) keeps https but does not check the server's certificate, and prints a warning to the standard error.

The token is sent only to the scheme and host of the server address, the case of the host and a default port (`:443` for https, `:80` for http) aside. A redirect of the server to another scheme or host is not followed: the command fails with `the server redirects to <url>; set the server to that address`.

## Updates

Stratim's woodpecker-cli does not check for updates and does not contact any other server than yours. `woodpecker-cli update` installs nothing: install a new woodpecker-cli from your Stratim server's release.
