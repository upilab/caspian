[Home](../../README.md) > [Configuration](../configuration.md) > Give the agent instructions

# Give the agent instructions

Write down once how your project works, and every agent reads it. Without it, the agent asks or guesses which repository to clone, how to test and what to leave alone.

1. Open `caspian/AGENTS.md` in the setup repository. `caspian init` made it, with a section for each topic and an example in each.
2. Replace the examples with your project's text.
3. Apply it with `caspian restart main`.

In the VM, the agent finds the text in `/work/AGENTS.md`. Codex, OpenCode, pi and agy read it when they start in `/work`, and Claude Code from every folder below it.

## 1. What to write

Short and exact text works best. An example:

```markdown
# The project shop

An online store: customers order, the warehouse ships.

## Repositories

- https://gitlab.com/acme/shop-web.git: the web shop (TypeScript)
- https://gitlab.com/acme/shop-api.git: the API behind it (Python)

## Testing

- `make test` in each repository, before every push.

## How to work

- Work on a branch, and open a merge request. Never push to main.

## Ask first

Stop and ask before you add a dependency or change the database.
```

- **Say what the agent cannot find out,** such as who decides, and which test server to use. The code says the rest.
- **Never write a token or a password.** The file goes into the VM.
- **Ask the agent to improve it.** The agent cannot change the file, but can write a proposal for you.

## 2. Rules for all projects

The text has three parts, and the VM gets all of them in this order:

| Part | File | Holds |
|---|---|---|
| 1. Caspian | Built in | What the agent may do in the VM, and to ask you for access |
| 2. The org | `~/.caspian/orgs/<org>/AGENTS.md` | Your rules for all projects of the org |
| 3. The project | `caspian/AGENTS.md` | What only this project needs |

> [!NOTE]
> Instructions are advice, not a border. An agent can overlook or ignore them. What an agent must not be able to do belongs in the rules for the [network](allow_a_destination.md) and in the rights of the [tokens](gitlab.md#1-make-a-token-for-the-agent).
