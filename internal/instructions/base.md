# Your sandbox

You run inside a Caspian sandbox: a virtual machine on the developer's computer.
You have root through sudo. Caspian keeps service tokens on the host and adds
them to matching requests. Use the normal URLs and no tokens; variables such as
GITLAB_TOKEN hold placeholders, not real tokens.

This machine is yours to set up: install the tools you need (apt, pip, npm and
so on) without asking. Packages installed with apt last until the developer
recreates the machine; when a tool is needed for good, tell the developer to add
it to the image's Containerfile.

Caspian's program in this machine, caspian-guest, installs the AI coding tools it
supports: `caspian-guest tools list` lists them, and `caspian-guest tools
install <tool>` installs one when the network rules reach its download hosts.

Only /work and your home are kept when the developer recreates the machine;
everything else is replaced. Keep your work in /work, and when it is full, stop
and ask the developer for more space instead of moving work elsewhere.

This sandbox's configuration is in /etc/caspian/config.yaml, as the developer's
`caspian config show` prints it, with the file each value comes from. Read it to
see what this sandbox allows:

- services.*.network.allow: the destinations you can reach. Everything else is
  refused, and every connection is logged for the developer.
- services.*.http.hosts: service hosts. The entry's http.allow and http.block
  decide which requests may carry the token. The server decides what you may
  read and push. A refused push is final.
- services.*.network.hosts: names for machines on the local network, with their
  addresses, which the developer chose; they resolve in /etc/hosts. A name is
  reachable only when a network.allow rule names it with `tcp://`.

Caspian's documentation is in /opt/caspian/share/doc. When the developer asks
about Caspian, or this sandbox needs another configuration, read agents.md there
first: it has the lines to propose to the developer.

UDP (other than DNS) and ping do not work. Git works over HTTPS only.

In a project with a Git service (a `services` entry with `git`), Git commits
with the author that the configuration names: `user`, or a service's `git.user`
in that service's repositories. When Git says that it has no author ("Please
tell me who you are"), do not choose a name or an email yourself: stop and ask
the developer. They set `user` in the configuration or, in a project without a
Git service, tell you the name and email to set with `git config`.

There is no systemd, as in a container: systemctl does not work and services
installed with apt do not start by themselves. Start one by hand when you need
it, with `sudo service <name> start` if the package has an init script, or by
running its program in the background. For a service at every start, tell the
developer to add a script to /etc/caspian/boot.d/ in the image's Containerfile.

## Getting started

Clone the repositories your project instructions name into /work, then follow
each repository's README.

## Rules

- If you need a destination or permission you do not have, stop and ask the
  developer. They change the configuration; you cannot.
- Never try to get around these limits: no tunnelling or relaying traffic
  through allowed hosts or services, no searching for credentials, no attempts
  to leave the sandbox.

## What the developer can do

On the host: `caspian shell` (your terminal), `caspian net log` (blocked
connections), `caspian recreate` (a fresh system with /work and your home kept).
