[Home](../../README.md) > [Configuration](../configuration.md) > Let the VM reach a destination

# Let the VM reach a destination

The VM reaches only the destinations that your configuration allows. Use this page when the agent, or a command in the VM, cannot reach a server that it needs.

> [!NOTE]
> A blocked destination looks as if its name did not exist: `Could not resolve host: example.org`.

## 1. Allow what was blocked

Run these commands on the host, in the project's folder.

1. See what was blocked:

   ```sh
   caspian net log main
   ```

   ```text
   16:58:03  blocked  dns         example.org  no allow rule names it
   ```

2. Ask for the rules that would allow it:

   ```sh
   caspian net log main --suggest
   ```

   ```text
   services:
     hello:
       network:
         allow: ["example.org"]
   ```

   These are candidate rules for eligible blocked destinations, not a diagnosis of every refusal. Allow only what the agent needs. A `full` event means the [network log](../troubleshooting.md#3-a-connection-or-a-login-fails) reached 64 MiB for this run and stopped recording.

3. Add the entry to `caspian.yaml`, under the line `services:` that is already there. Do not paste a second `services:`. The file then looks like this:

   ```yaml
   services:
     developer-basic:
       from: module.developer.basic
     hello:
       network:
         allow: ["example.org"]
   ```

   When the entry `hello:` exists already, add the name to its list.

4. Check the file, then restart the instance, which reads its rules when it starts:

   ```sh
   caspian config check
   caspian restart main
   ```

   A restart ends the programs in the VM. It refuses while something is connected; `caspian restart --now main` closes the connections first.

5. Try again:

   ```sh
   caspian shell main -- curl -sS -o /dev/null -w "%{http_code}\n" https://example.org
   ```

   ```text
   200
   ```

## 2. Write a rule yourself

| To reach | Write |
|---|---|
| A website or an HTTPS API (ports 80 and 443) | `example.org` |
| All its subdomains, but not `example.org` itself | `"*.example.org"` |
| Another port | `tcp://git.example.org:22` |
| A machine on your own network | `tcp://192.168.1.50:22` |
| The whole public internet, without your own network | `"*"` |

- `"*"` includes every name on the internet, so you need no other rule for a website.
- A rule that starts with `*` needs the quotes.
- No rule allows UDP or `ping`: [the VM has TCP and DNS only](../understand/vm_differences.md).

## 3. Choose who gets the rule

| File | The rule is for |
|---|---|
| `caspian.yaml` | Everyone who works on the project |
| `caspian.local.yaml`, beside it | You alone. Git ignores the file |
| `~/.caspian/orgs/<org>/org.yaml` | All projects of the org, on your machine |

## 4. What a rule opens

> [!WARNING]
> The agent can send data to every destination that you allow. The agent can read everything in the VM, your code included, and Caspian does not look at what goes out.

- **Prefer names to `"*"`,** which lets data go anywhere.
- **Think twice about a site where anyone can upload.**
- **A rule gives no login.** For a server that needs a token, [add a service](your_own_service.md): then the agent never sees the token.
