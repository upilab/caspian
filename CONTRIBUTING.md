# Contributing to Caspian

How to change Caspian, check your change and send it to us. To use Caspian, read the [documentation](README.md) instead.

## How it works

We develop Caspian in a private repository, and publish its source on [GitHub](https://github.com/upilab/caspian) with each release. So we do not merge a pull request there. When we accept yours, we apply it in our repository, tell you in the pull request, and close it. The next release has your change.

Each release is one commit on GitHub, so your own commits do not appear there.

## Before you start

- **[Open an issue](https://github.com/upilab/caspian/issues/new) first** when your change does more than fix a defect. Then we agree on the change before you write it.
- **Ask before you add a dependency,** or change a command or a configuration key. Users depend on them.
- **Never open an issue for a security problem.** [Report it privately](https://github.com/upilab/caspian/security/advisories/new).

## Prepare your machine

You need these tools. We check every change with these versions:

| Tool | Version | Used for |
|---|---|---|
| Go | The `toolchain` line of `go.mod` (1.27.5) | Building and running unit tests |
| `jq` | System package | Testing AI tool installation scripts |
| golangci-lint | 2.15.0 | Checking and formatting Go |
| shellcheck | 0.11.0 | Checking shell scripts |
| shfmt | 3.14.1 | Formatting shell scripts |
| ruff | 0.17.3 | Checking and formatting Python |
| markdownlint-cli2 | 0.24.0 | Checking Markdown |

On Ubuntu 26.04:

```sh
sudo apt-get update
sudo apt-get install -y git make python3 jq golang-go shellcheck pipx nodejs npm

# Ubuntu's Go is older, and fetches the right version by itself.
GOBIN=~/.local/bin go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
GOBIN=~/.local/bin go install mvdan.cc/sh/v3/cmd/shfmt@v3.14.1
pipx install ruff==0.17.3
npm config set prefix ~/.local && npm install --global markdownlint-cli2@0.24.0
```

The tools land in `~/.local/bin`, which must be on your `PATH`.

## Find your way

| Folder | Holds |
|---|---|
| `cmd/caspian/` | The program on the host: one file for each group of commands, without logic |
| `cmd/caspian-init/` | The program that starts the VM, and answers the host from inside it |
| `cmd/caspian-guest/` | The program that installs tools in the VM |
| `internal/` | Everything else, one package for each responsibility |
| `components/` | What a release needs besides the programs: the kernel, the initramfs, the hypervisor and the disk that builds images |
| `schema/` | The schema of the configuration files |
| `test/` | The tests that need KVM, and the tests of the documentation |
| `doc/` | The documentation for users |

Each package and each file starts with a comment that says what it is responsible for.

## Test your change

| Command | Does |
|---|---|
| `scripts/lint.sh` | Runs the linters and the format checks: Go, Python, shell and Markdown |
| `go test ./...` | Runs the tests. Those that need KVM are skipped where `/dev/kvm` is missing |
| `CGO_ENABLED=1 go test -race ./...` | Looks for data races. It needs a C compiler |
| `go test ./test -run TestDocumentation` | Checks the documentation: its examples, links and pictures, and that the reference is complete |

These need no KVM and no access to anything of ours. Run them before you send your change.

### Build all of Caspian

> [!NOTE]
> For now, only maintainers can do this and run the tests that start VMs. `scripts/build.py` downloads the kernel and the other components from our private repository, with a token in `GITLAB_TOKEN`. We build your change and run these tests on it.

This builds a clean commit, and publishes nothing:

```sh
scripts/build.py
.release/<version>/release/caspian-linux-amd64 setup
```

### The test machine

Tests that start VMs require a machine with `/dev/kvm`. This can be a different machine from the one you use for development:

1. Give that machine a user in the group `kvm`, without `sudo`, whom you can reach with `ssh` and a key.
2. Set `TEST_MACHINE` to its address, in your shell or in the file `.env` at the top of the repository, which Git ignores: `export TEST_MACHINE=<address>`.
3. On the test machine, install Git, Make, Python 3, `jq`, `tar`, `virtiofsd`, `sshfs`, `procps`, the OpenSSH client, `script` (from `bsdutils` on Ubuntu) and Go. Make sure `go` is on `PATH` in a noninteractive SSH session.
4. On the development machine, run `scripts/build.py` as above: it downloads the pinned components and builds a static `mke2fs`. Set `out` to the folder that it names, `.release/<version>/release`. With `TEST_MACHINE` exported, install the files under the default names:

   ```sh
   ssh "$TEST_MACHINE" 'mkdir -p ~/caspian-components'
   gzip -dc "$out"/components/kernel/*/vmlinux.gz | ssh "$TEST_MACHINE" 'cat > ~/caspian-components/vmlinux'
   gzip -dc "$out"/components/builder/*/builder.ext4.gz | ssh "$TEST_MACHINE" 'cat > ~/caspian-components/builder.ext4'
   scp "$out"/components/cloud-hypervisor/*/cloud-hypervisor .release/initramfs-work/mke2fs "$TEST_MACHINE:caspian-components/"
   ssh "$TEST_MACHINE" 'cd ~/caspian-components && chmod +x cloud-hypervisor mke2fs'
   ```

`scripts/test-on-machine.sh` copies the working tree over SSH. Apart from `TEST_MACHINE`, the settings below apply on the test machine:

| Setting | Default or source |
|---|---|
| `TEST_MACHINE` | SSH destination in your environment or the repository's `.env` |
| `CASPIAN_COMPONENTS` | `~/caspian-components` |
| `CASPIAN_TEST_SECRETS` | `~/caspian-work/secrets/test_tokens` |
| `CASPIAN_TEST_CACHE` | `~/caspian-test-cache` |
| `TMPDIR` | The script sets `~/caspian-test-tmp` |

Shell and lifecycle tests do not need service tokens. Tests that contact authenticated services need the test machine's private token file. Keep it outside the checkout. Check for skips as well as errors.

On the development machine, check access and run one VM test before the full suite:

```sh
ssh "$TEST_MACHINE" 'test -r /dev/kvm && test -w /dev/kvm && go version'
scripts/test-on-machine.sh -v -run TestShellAndObservability ./test/
scripts/test-on-machine.sh -v ./...
```

Use a machine that you can set up again: the tests build images and start VMs. A skipped test is not a passed test, so say in your pull request which of them you ran.

## Write the code

- **Keep it simple.** A person who does not write Go every day must be able to audit it. The plain solution is better than the clever one.
- **Reuse what is there.** Before you write a new way to do something, look for the one that the code has.
- **Go is for the product, with shell scripts in the VM.** Python is only for building and testing, with its standard library.
- **Everything from the VM is hostile.** That includes messages, file names, logs and symbolic links. Limit its size, set a deadline, check its form, and clean it before you print it.
- **Never print, log or send a secret.** Only `internal/secrets` reads them.
- **Comments say why,** not what the code does. Every file starts with what it is for.
- **A change of behavior comes with a test,** and a fix with a test that fails without it.

## Write the text

This holds for comments, messages, documentation and commits:

- American English, short sentences, common words. Say who does what.
- The same word for the same thing, every time. Say "the agent" each time, not "he". The developer is "they".
- An error says what happened, and names the command that fixes it.
- Do not wrap paragraphs in Markdown.

When your change shows to users, change the documentation in the same pull request, and add a line to `CHANGELOG.md` under *Unreleased*: what changes for them, and what they must do. The tests tell you when a command or a configuration key is missing in the [reference](doc/configuration.md).

## Open a pull request

1. Start your branch from `main`, and keep one change in one pull request.
2. Write commits whose first line says what changes, and whose text says why.
3. Open the pull request as a draft, and mark it as ready when others can review it.
4. Describe three things: what changes and why, what a developer must know, and what you tested.

Leave out what is confidential: addresses, names of machines, accounts and tokens. Do not sign commits or descriptions with the name of a tool.

In a review, answer each point in its thread. The person who wrote it closes it. Say so when you disagree, with your reasons: a maintainer decides.

## License

Caspian is under the [Apache License 2.0](LICENSE), and so is everything that you contribute, as section 5 of the license says.
