[Home](../../README.md) > [Understand Caspian](../understand.md) > Glossary

# Glossary

| Term | Meaning |
|---|---|
| **Agent** | The AI that works in the VM, such as Claude Code |
| **Background** | An instance in the background keeps running without a connection, until you stop it. `caspian start` puts it there |
| **Base image** | The minimal Linux system that the images of an org are built on |
| **Connection** | An open shell, SSH or editor session, a mounted folder, or a forwarded port in use |
| **Containerfile** | The file that describes the image of a project: `caspian/image/Containerfile` |
| **Entry** | A named item under `services` in the configuration. It can contain a token, network rules, ports, variables and tools |
| **Host** | Your machine, where Caspian runs |
| **Image** | The system that a VM starts with |
| **Instance** | A VM of a project, with its own disks. The first one is called `main` |
| **Module** | A ready-made entry that you use with `from` |
| **Org** | A group of projects that share settings and tokens. The default org is `personal` |
| **Placeholder** | A value that the VM has in place of a token. It is not secret |
| **Project** | What you work on: a configuration, an image, and one or more instances |
| **Rule** | A setting that allows a destination, or a request with a token |
| **Secret** | A token that Caspian stores on your machine |
| **Service** | A server that the agent uses with a token, without seeing the token |
| **Setup repository** | The folder with the `caspian.yaml` of a project. It is on your machine, and the agent cannot change it |
| **Shared folder** | A folder on your machine that is also available in the VM |
| **Swap** | Disk space that a VM uses when it runs out of memory. It is much slower than memory |
| **VM** | A virtual machine: a computer that runs as a program on your machine |
