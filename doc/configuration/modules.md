[Home](../../README.md) > [Configuration](../configuration.md) > Built-in modules

# Built-in modules

A module fills an entry of `services`. `caspian config defaults` prints all of them in full.

## 1. Services with a token

A secret's name comes from the entry's name. These are the names for the entries `anthropic` and `gitlab`:

| Module | Gives access to | Secret | Variable in the VM |
|---|---|---|---|
| `module.anthropic.subscription` | Claude, with a subscription | `anthropic_subscription_token` | `CLAUDE_CODE_OAUTH_TOKEN` |
| `module.anthropic.api` | Claude, with an API key | `anthropic_api_key` | `ANTHROPIC_API_KEY` |
| `module.gitlab.api` | A GitLab server: Git over HTTPS and the API | `gitlab_token` | `GITLAB_TOKEN` |

### 1.1 Options

Set them with `with`:

| Option | Means | Default |
|---|---|---|
| `host` | The server | `api.anthropic.com`, or `gitlab.com` |
| `secret` | The name of the secret | From the entry's name, as above |
| `variable` | The variable that holds the placeholder | As above |
| `username` | GitLab only: the user that Git sends | `oauth2` |
| `lfs` | GitLab only: allow [Git LFS](gitlab.md#5-large-files-git-lfs) | `false` |

```yaml
services:
  gitlab_corp:
    from: module.gitlab.api
    with:
      host: gitlab.example.com
      variable: CORP_GITLAB_TOKEN
```

Each module opens its `host`, and adds the token only to the requests that it lists. `caspian config show main` prints the list.

## 2. Tools

| Module | Installs | Opens |
|---|---|---|
| `module.developer.basic` | Git, Vim, nano, less, curl, wget, ps and top, bash completion, ip, nc and dig | Nothing |
| `module.tools.claude-code` | Claude Code | `claude.ai`, `downloads.claude.ai` |
| `module.tools.codex` | Codex | `github.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com` |
| `module.tools.opencode` | OpenCode | `opencode.ai`, `raw.githubusercontent.com`, `github.com`, `objects.githubusercontent.com`, `release-assets.githubusercontent.com` |
| `module.tools.pi` | pi | `registry.npmjs.org` |
| `module.tools.agy` | Antigravity (agy) | `antigravity.google`, `antigravity-cli-auto-updater-974169037036.us-central1.run.app`, `storage.googleapis.com` |

A tool downloads itself and its updates from these servers. The servers of its AI provider are not in the list.

## 3. What every VM reaches

These entries are in Caspian's defaults, without a line in your files. `false` turns one off, such as `vscode: false`.

| Entry | For |
|---|---|
| `ubuntu` | Ubuntu's packages |
| `pypi` | Python's packages |
| `npm` | Packages of Node.js |
| `vscode` | VS Code's server and extensions |

## 4. Write your own module

Use one when several projects need the same service. Write it in the org's folder, such as `~/.caspian/orgs/personal/modules/tickets.yaml`:

```yaml
modules:
  tickets:
    description: Reads tickets.
    params:
      host:
        type: string
        default: tickets.example.org
    config:
      http:
        hosts: ["{{.host}}"]
        token: $secret.tickets_token
        allow: ["GET /api/tickets/**"]
      network:
        allow: ["{{.host}}"]
      env:
        TICKETS_TOKEN: $secret.tickets_token.placeholder
```

Each project of the org then needs one line, `tickets: {from: module.tickets}`, under `services`. [Use a service of your own](your_own_service.md) explains the keys.
