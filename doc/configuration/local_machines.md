[Home](../../README.md) > [Configuration](../configuration.md) > Reach machines on your network by name

# Reach machines on your network by name

Use this page when the agent works with a machine on your own network, such as a test device, and should call it by a name.

1. Add the name with its address, and a rule that opens its port, to `caspian.yaml`:

   ```yaml
   services:
     lab:
       network:
         hosts:
           testbox: 192.168.1.50
         allow: ["tcp://testbox:22"]
   ```

2. Apply it:

   ```sh
   caspian config check
   caspian restart main
   ```

3. Check it in the VM:

   ```sh
   ssh testbox
   ```

The name is in `/etc/hosts` of the VM, so every program finds it. Its address is an IPv4 address.

> [!NOTE]
> A name gives no access. Without the rule in `allow`, the connection is refused.

## 1. Write the rule

| To open | Write |
|---|---|
| One port | `tcp://testbox:22` |
| A few ports | `tcp://testbox:8000-8010` |
| All ports of the machine | `tcp://testbox` |

A rule for such a name always starts with `tcp://`. Its web server is `tcp://testbox:443`, not `testbox`.

## 2. Share the names in a team

Define machine names once for the whole org in `~/.caspian/orgs/<org>/org.yaml`. All its projects then know the names. Leave the rules in each project's `caspian.yaml`, so that a project reaches only the machines that it needs.

> [!WARNING]
> The agent can use everything that answers on the port. A device without a password is open to the agent.
