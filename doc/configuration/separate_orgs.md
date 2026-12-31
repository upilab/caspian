[Home](../../README.md) > [Configuration](../configuration.md) > Keep your orgs separate

# Keep your orgs separate

An *org* groups projects that share settings, tokens, agent instructions and images. Each project belongs to one org. By default, orgs are separate.

Use different orgs to keep personal projects separate from work projects, or to group projects by the access they need.

1. Make the org. The name has small letters, digits and `-`:

   ```sh
   caspian org add acme
   ```

2. Create a project in the org:

   ```sh
   mkdir shop-caspian && cd shop-caspian
   caspian init --org acme
   ```

   In a project that exists, change `project.org` in `caspian.yaml`. An instance keeps the org that it was created in, so do that before you create one.

3. Store the token in the org:

   ```sh
   caspian secret set acme gitlab_token
   ```

`personal` is your own org. Caspian makes it for you, and uses it when you name no other.

## 1. Settings for all projects in an org

They go in `~/.caspian/orgs/acme/org.yaml`. Every project of the org gets them:

<!-- caspian-test: org.yaml -->
```yaml
services:
  gitlab: {from: module.gitlab.api, with: {host: gitlab.example.com}}
  claude-code: {from: module.tools.claude-code}
user:
  email: jane@acme.example
```

| In `~/.caspian/orgs/acme/` | Is for |
|---|---|
| `org.yaml` | Settings of all projects |
| `AGENTS.md` | [Instructions for the agents](agent_instructions.md) of all projects |
| `secrets/` | The tokens. Nobody but you can read this folder |
| `modules/` | Modules of your own |

## 2. What stays separate

Check `project.other_orgs`, explicit includes from other orgs and shared folders. These can give a project access to another org's resources. Without these exceptions:

- **The tokens.** A project finds only its own org's tokens.
- **The VMs.** They cannot reach each other, and share no disk.
- **The images and the build cache.** Each org has its own images and build cache.

> [!NOTE]
> The memory of your machine is one: the VMs of all orgs share `limits.memory`.

## 3. Remove an org

> [!CAUTION]
> This deletes the org's instances with the work in them, its images, settings and tokens. The setup repositories stay.

```sh
caspian org rm acme
```

It refuses while an instance of the org runs, and asks you to type the org's name.
