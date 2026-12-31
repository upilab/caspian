[Home](../../README.md) > [Configuration](../configuration.md) > Set the author of the commits

# Set the author of the commits

Git needs a name and an email for each commit. `caspian setup` asked you for them. Caspian uses them by default in projects with a Git service. They are in `~/.caspian/host.yaml`:

```yaml
user:
  name: Jane Doe
  email: jane@example.org
```

After a change, restart the instance: `caspian restart main`. To check it, run `git config user.email` in the VM.

> [!NOTE]
> This works in projects with a Git service, such as [GitLab](gitlab.md). In another project, set the author in the VM: `git config --global user.name "Jane Doe"`, and the same for `user.email`.

## 1. Another author in some places

Write only what differs. The rest comes from `host.yaml`.

| For | Write it in |
|---|---|
| All projects in an org | `user` in `~/.caspian/orgs/<org>/org.yaml` |
| One project | `user` in `caspian.local.yaml` |
| One instance, such as the agent's | `user` in the instance's section |
| One Git server | `git.user` in the server's entry |

An instance where the agent commits with a separate name:

```yaml
instances:
  main:
    user:
      name: Shop Agent
      email: shop-agent@example.org
```

Another email for one server only:

```yaml
services:
  gitlab:
    from: module.gitlab.api
    git:
      user:
        email: jane@users.noreply.example.org
```

- **Do not write your name in `caspian.yaml`.** Your team shares that file, and all their commits would have your name.
- **A name that you set in the VM wins.** To use the configuration's again, run `git config --global --unset user.name` there, and the same for `user.email`.
- **The author is only a name.** It does not say which account pushes: that is the account of the token.
