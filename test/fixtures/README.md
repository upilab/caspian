# Example project

The system and performance tests, and the developers' manual checks, all use this one small project:

- [`project1-caspian/`](project1-caspian/): the project's setup repository, with `caspian.yaml`, and in its `caspian/` folder the Containerfile of its image and its `AGENTS.md` layer. It has the layout that `caspian init` writes.
- [`project1/`](project1/): the code repository the agent works on. Tests turn it into a Git repository (or push it to the GitLab test project) when they need one.

The Containerfile starts from Ubuntu rather than `caspian/1/ubuntu:26.04`, so most tests build a small image quickly; it provides what Caspian requires from an image: `sshd`, the user `dev` with `sudo` and a home, `/bin/sh` and `update-ca-certificates`. `TestImageFromBase` and `TestOtherAgentsReadInstructions` start from `caspian/1/ubuntu:26.04`, which the builder builds in the test's build cache.
