[Home](../../README.md) > [Configuration](../configuration.md) > Which file sets what

# Which file sets what

What a VM gets comes from several small files. Most projects need only one, `caspian.yaml`. The others exist because some settings belong to you, to your org or to one VM.

![Seven layers, from general to specific: Caspian's defaults, host.yaml, org.yaml, caspian.yaml, caspian.name.yaml, caspian.local.yaml, and the section of one instance. A later file wins.](../images/configuration_files.drawio.png)

## 1. Where to write a setting

| The setting is for | File | In Git |
|---|---|---|
| Your team's project | `caspian.yaml`, at the top of the setup repository | Yes |
| The same project, in a file of its own | `caspian.<name>.yaml` beside it. Caspian loads every such file | Yes |
| You alone, in this project | `caspian.local.yaml` beside it | No |
| One instance | `instances.<name>` in one of these files | As the file |
| All projects in an org | `~/.caspian/orgs/<org>/org.yaml` | No |
| Your machine: the memory for all VMs, your name and email | `~/.caspian/host.yaml` | No |
| A token | None of them. `caspian secret set` stores it in a folder of its own | Never |

Your team gets `caspian.yaml`, so write nothing there that only works on your machine.

## 2. Which value wins

Caspian reads the files in the order of the picture:

- **A single value:** the last file wins. With `memory: 4GB` in `caspian.yaml` and `memory: 8GB` in `caspian.local.yaml`, the VM gets 8 GB.
- **A list grows.** Each file adds to it. To take something away, write the key with `_remove`, or empty the list first with `_clear`:

  ```yaml
  services:
    pypi:
      network:
        allow_remove: [files.pythonhosted.org]
  ```

- **An entry of `services` changes by its name.** `false` turns it off:

  ```yaml
  services:
    vscode: false
  ```

- **A key with nothing after it changes nothing.**

To see the result, and the file that each value comes from:

```sh
caspian config show main
```

```text
resources:
  cpu: 2                                         # caspian.yaml
  memory: 8GB                                    # caspian.local.yaml
  disk: 40GB                                     # defaults.yaml
```

## 3. Entries and modules

Everything that the VM may use is an *entry* under `services`. You choose its name. An entry can hold a token, network rules, ports, variables and tools:

```yaml
services:
  docs:
    network:
      allow: ["docs.python.org"]
```

A *module* is an entry that somebody wrote before. You name it with `from`, and change its options with `with`:

```yaml
services:
  gitlab:
    from: module.gitlab.api
    with: {host: gitlab.example.com}
```

[The built-in modules](modules.md) are in the reference, and [every key](keys.md) too. For the same entry in many projects, write a module of your own in `~/.caspian/orgs/<org>/modules/`.

## 4. When a change applies

A VM gets its configuration when it starts. So after a change:

| You changed | Run |
|---|---|
| Almost everything | `caspian restart main` |
| The Containerfile or a tool | Raise the version in `project.image`, then `caspian recreate main` |
| A token | Nothing. The next request uses the new one |

> [!TIP]
> `caspian config check` finds typing mistakes and missing tokens, and changes nothing. Run it after each change. Editors such as VS Code check the files while you type.
