[Home](../README.md) > Configuration

# Configuration

You configure a project in its `caspian.yaml`, on the host. After a change, run `caspian config check`. Most changes take effect after `caspian restart main`. See [What applies a change](configuration/keys.md#1-what-applies-a-change) for exceptions.

Start with a [configuration example](configuration/examples.md) that is close to your project, or look for one thing:

## 1. Give the agent access

- [Use Claude](configuration/anthropic.md): with a subscription or an API key
- [Use GitLab](configuration/gitlab.md): Git, merge requests and pipelines, on gitlab.com or your own server
- [Use a service of your own](configuration/your_own_service.md): any other HTTP service, without showing its token
- [Let the VM reach a destination](configuration/allow_a_destination.md): a website, a package registry or a server
- [Reach machines on your network by name](configuration/local_machines.md): names for addresses that only you know

## 2. Set up the VM

- [Install tools and packages](configuration/tools.md): AI tools, Ubuntu's packages, and services at every start
- [Give the VM more memory, CPUs or disk](configuration/resources.md): for heavy builds and big repositories
- [Open a port of the VM](configuration/ports.md): see the VM's web server in your browser
- [Share a folder with the VM](configuration/shared_folder.md): exchange files with the agent
- [Use VS Code](configuration/editor.md): in the browser, or over SSH
- [Run more than one instance](configuration/more_instances.md): a second VM of the project

## 3. Work as a team

- [Give the agent instructions](configuration/agent_instructions.md): how your project works
- [Set the author of the commits](configuration/commit_author.md): the name and email in Git
- [Keep your orgs separate](configuration/separate_orgs.md): group projects by the settings and tokens they share

## 4. Look things up

- [Which file sets what](configuration/configuration_files.md): where you write a setting, and which file wins
- [Configuration keys](configuration/keys.md): every key, with its default and what applies a change
- [Built-in modules](configuration/modules.md): every module, with its options, its secret and what it opens
- [Caspian's files](configuration/files.md): every place on your machine, its size, and what removes it

> [!TIP]
> `caspian config show main` shows the configuration for the next start and the source of each value. Inside the VM, `/etc/caspian/config.yaml` shows what it received at its last start.
