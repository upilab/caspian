# Security

Caspian keeps an AI agent and your tokens apart, so we take every way around that seriously.

## Report a weakness

**Do not open an issue for it.** An issue is public before there is a fix. [Report it privately](https://github.com/upilab/caspian/security/advisories/new) on GitHub instead. Only you and the maintainers can read the report.

Tell us:

- what an attacker needs, and what they get
- the steps to see it
- the output of `caspian --version` and `caspian doctor`

Never send a real token. If one of yours was exposed, revoke it first.

We answer in the report, and tell you there when a release has the fix. If you want, the notes of that release name you.

## Which versions get fixes

Only the latest release. `caspian self-update` installs it.

## What counts

A program in the VM is hostile by definition. So these are weaknesses, among others:

- it reads a token, or sends one where your rules do not allow it
- it reaches a destination that your rules do not allow
- it reads or changes a file on your machine that you did not share
- it runs a program on your machine
- `caspian self-update` installs something that we did not sign

[Security](doc/understand/security.md#3-what-is-not-protected) lists what Caspian does not protect. A report about something on that list is welcome as an [issue](https://github.com/upilab/caspian/issues/new).
