[Home](../../README.md) > [Configuration](../configuration.md) > Use a service of your own

# Use a service of your own

Use this page when the agent needs an HTTP service that wants a token, and Caspian has no module for it. The token stays on the host. Caspian adds it only to the requests that you allow.

## 1. Describe the service

This example gives the agent read access to a ticket system. Add it to `caspian.yaml`, under `services:`:

```yaml
services:
  tickets:
    http:
      hosts: [tickets.example.org]
      token: $secret.tickets_token
      allow: ["GET /api/tickets/**"]
    network:
      allow: [tickets.example.org]
    env:
      TICKETS_TOKEN: $secret.tickets_token.placeholder
```

| Key | Says |
|---|---|
| `http.hosts` | The servers that get the token |
| `http.token` | The secret with the real token. Only its name goes in the file |
| `http.allow` | The requests that may carry the token: the method and the path |
| `network.allow` | The VM may connect to the server at all |
| `env` | The variable with the placeholder, for the tool that sends it |

Then store the token and apply the change:

```sh
caspian secret set personal tickets_token
caspian config check
caspian restart main
```

## 2. Check it

In the VM, send the placeholder where the service expects the token:

```sh
curl -H "Authorization: Bearer $TICKETS_TOKEN" https://tickets.example.org/api/tickets/1
```

On the host, `caspian net log main` shows what happened to each request:

```text
20:41:05  allowed  service     tickets.example.org  rule tickets; GET /api/tickets/1
20:41:05  blocked  service     tickets.example.org  rule tickets; no http.allow rule matches
```

A request without the placeholder goes out as it is, without a token.

## 3. Write the rules

A rule is a method and a path, such as `"GET /api/tickets/*"`:

| In a rule | Means |
|---|---|
| `GET`, `POST` … | That method, in capital letters. `*` means every method |
| `*` in the path | Anything between two slashes |
| `**` in the path | Anything, slashes included |

- **Start with the reads that the agent needs,** and add one rule at a time. The log names the service and reason for a refusal. It may omit the method and path. Check client diagnostics or the service's API documentation before changing the rules.
- **`http.block` takes requests out again,** and wins over `allow`: `block: ["GET /api/tickets/*/secret"]`.
- **Block every request that makes or shows a token.** With such a request, the agent gets a credential that works without Caspian.
- **The text after `?` does not count** for a rule.

## 4. Other cases

> [!WARNING]
> Prefer HTTPS. With plain HTTP, the VM sees a placeholder but the real token travels unencrypted from Caspian to the server.

Limit what the token can read. A permitted response can contain other credentials, signed URLs or sensitive data.

| The service … | Write |
|---|---|
| Wants the token in another header, such as `X-Api-Key` | `headers: [X-Api-Key]` under `http` |
| Uses another port | The port in both places: `hosts: ["llm.example.org:11434"]` and `allow: ["tcp://llm.example.org:11434"]` |
| Speaks plain HTTP on your network | The same, always with its port |
| Is a Git server | A `git` section, which gives Git the placeholder. See below |

For a Git server over HTTPS, allow the three requests that Git makes. The agent then clones and pushes with the normal address:

```yaml
services:
  forge:
    http:
      hosts: [git.example.org]
      token: $secret.forge_token
      allow:
        - "GET /**/*.git/info/refs"
        - "POST /**/*.git/git-upload-pack"    # clone and fetch
        - "POST /**/*.git/git-receive-pack"   # push
    git:
      username: oauth2
      placeholder: $secret.forge_token.placeholder
    network:
      allow: [git.example.org]
```

`username` is what the server wants beside a token. Look it up in its documentation.

> [!WARNING]
> The agent can do everything that the token and your rules allow. Use a server where the agent cannot publish code that receives these requests, and make a separate token for the agent.

To use the same service in many projects, put the entry in the org's `org.yaml`: see [Which file sets what](configuration_files.md).
