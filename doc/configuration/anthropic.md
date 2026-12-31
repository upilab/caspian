[Home](../../README.md) > [Configuration](../configuration.md) > Use Claude

# Use Claude

This gives the VM access to Claude. The token stays on the host, and the agent never logs in.

## 1. Choose the token

| You have | Module | Secret to store |
|---|---|---|
| A Claude subscription (Pro, Max, Team or Enterprise) | `module.anthropic.subscription` | `anthropic_subscription_token` |
| An API key, paid by use | `module.anthropic.api` | `anthropic_api_key` |

Use one of the two in a project.

## 2. With a subscription

1. Make a token on the host, with Claude Code installed there. It is valid for one year:

   ```sh
   claude setup-token
   ```

2. Store it. `personal` is the org of your project, which `project.org` in `caspian.yaml` names:

   ```sh
   caspian secret set personal anthropic_subscription_token
   ```

   Paste the token as one line. At the second question, press Enter.

3. Add these entries to `caspian.yaml`, under `services:`. In a new project, they are there already: remove the `#~` and the space after it.

   ```yaml
   services:
     anthropic: {from: module.anthropic.subscription}
     claude-code: {from: module.tools.claude-code}
   ```

   The first entry gives access to Claude, and the second installs Claude Code.

4. Claude Code becomes a part of the image, so raise the image's version in `caspian.yaml`, such as from `"hello:1"` to `"hello:2"`. Then:

   ```sh
   caspian config check
   caspian recreate main
   ```

   For a project without an instance, it is `caspian create`.

## 3. With an API key

Make the key in the [Claude Console](https://platform.claude.com/), in a workspace of its own, so that you can limit what it spends. Then follow the same steps with the other module and secret:

```yaml
services:
  anthropic: {from: module.anthropic.api}
  claude-code: {from: module.tools.claude-code}
```

```sh
caspian secret set personal anthropic_api_key
```

## 4. Check it

```sh
caspian shell main -- claude -p "Say hello"
```

When Claude does not answer, `caspian net log main` shows why. `the server rejected the token` means that the token is wrong or expired: make a new one and store it under the same name. No restart is needed.

## 5. What it opens

> [!WARNING]
> The agent can use your subscription, or spend the money of the API key, while the instance runs. The agent cannot read the token.

| Module | The token is added to requests for |
|---|---|
| `module.anthropic.subscription` | Messages, token counts and the list of models |
| `module.anthropic.api` | The same, and Message Batches, Files and Skills. Everything with access to the key's workspace shares its files and skills |

- **Claude Code's remote control and the connectors of claude.ai do not work** with a token from `setup-token`.
- **Do not share the token** of a subscription with other people: each developer stores their own.
