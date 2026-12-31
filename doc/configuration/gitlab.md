[Home](../../README.md) > [Configuration](../configuration.md) > Use GitLab

# Use GitLab

With this, the agent clones, pushes, opens merge requests and reads pipelines on gitlab.com or on your own GitLab server. The agent uses the normal addresses and tools, such as `git` and `glab`, and never sees the token.

## 1. Make a token for the agent

The token decides what the agent can do, so do not use your own. In your project on GitLab, open *Settings → Access tokens* and add one:

| Field | Choose |
|---|---|
| Role | Developer, so that protected branches stay protected |
| Scope | `api`, or only `read_repository` and `write_repository` when the agent needs Git alone |
| Expiration | A few months |

For several projects, use an access token of their group, or an account made for the agent. Never use an administrator's token.

Then look at *Settings → Repository → Protected branches*: Developers must not push or merge to `main`.

## 2. Add it to the project

1. Add the entry to `caspian.yaml`, under `services:`:

   ```yaml
   services:
     gitlab: {from: module.gitlab.api}
   ```

   For your own server, name it:

   ```yaml
   services:
     gitlab: {from: module.gitlab.api, with: {host: gitlab.example.com}}
   ```

2. Check which projects and instances use the secret. Replacing it affects **all of them**. In the setup repository, `caspian secret ls` shows usage in this project only.

   To use a separate token for `hello`, set `gitlab: {from: module.gitlab.api, with: {secret: hello_gitlab_token}}` under `services`. Keep any existing `host` option. Use `hello_gitlab_token` instead of `gitlab_token` below.

   Store the token in the org that `project.org` names:

   ```sh
   caspian secret set personal gitlab_token
   ```

3. Apply it:

   ```sh
   caspian config check
   caspian restart main
   ```

## 3. Check it

```sh
caspian shell main -- git ls-remote https://gitlab.com/<group>/<project>.git HEAD
```

It prints a commit. In the VM, use `https://` addresses that end in `.git`: Git over SSH does not work there.

## 4. Two GitLab servers

The secret has the name of the entry with `_token` after it. Both entries would set the variable `GITLAB_TOKEN`, so give the second another one:

```yaml
services:
  gitlab: {from: module.gitlab.api}
  gitlab_corp:
    from: module.gitlab.api
    with: {host: gitlab.example.com, variable: CORP_GITLAB_TOKEN}
```

The second needs the secret `gitlab_corp_token`.

## 5. Large files (Git LFS)

Git LFS is off, because GitLab then gives the VM a second credential that Caspian cannot keep back. It works outside Caspian too, until it expires, two hours by default. Without LFS, a clone gets small text files in place of the large ones.

To accept that:

```yaml
services:
  gitlab: {from: module.gitlab.api, with: {lfs: true}}
```

## 6. What it opens

> [!WARNING]
> The agent can do on GitLab what the token can do: push code, close issues, start pipelines. A pipeline runs code with the variables of your project, so protect the variables that the agent must not get.

- **Caspian refuses the requests that make new credentials,** such as access tokens, deploy keys and runners. It cannot know every way that a server offers, so keep the token's rights small.
- **GraphQL does not get the token.** A tool that needs it fails with `this request cannot carry the service token`.
- **Never give the agent access to the setup repository.** The agent could change the rules of the VM.
