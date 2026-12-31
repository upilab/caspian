[Home](../../README.md) > [Configuration](../configuration.md) > Use VS Code

# Use VS Code

There are two ways to edit the files of the VM with VS Code. They differ in what they open.

| Way | Good | Bad |
|---|---|---|
| [In the browser](#1-in-the-browser) | Nothing from the VM runs in your own VS Code | You start it yourself |
| [Remote-SSH](#2-with-remote-ssh) | Your normal VS Code window | Extensions from the VM act in your VS Code, on the host |

## 1. In the browser

VS Code runs in the VM, and you use it in a browser tab.

1. Open a port in `caspian.yaml`, then run `caspian restart main`:

   ```yaml
   services:
     editor:
       network:
         ports:
           8000: auto
   ```

2. Install VS Code's program in the VM. It stays in your home directory:

   ```sh
   mkdir -p ~/.local/bin
   curl -fsSL https://update.code.visualstudio.com/latest/cli-linux-x64/stable | tar -xz -C ~/.local/bin
   ```

3. Start it in the VM. The first time, it asks you to accept Microsoft's license:

   ```sh
   code serve-web --host 127.0.0.1 --port 8000
   ```

   ```text
   Web UI available at http://127.0.0.1:8000?tkn=r6Qo8DAepECTBJb…
   ```

4. On the host, `caspian status main` shows the host's port, such as `8000 → 127.0.0.1:34803`. Open the address of step 3 with that port, and a name of your choice before `.localhost`:

   ```text
   http://hello.localhost:34803/?tkn=r6Qo8DAepECTBJb…
   ```

   The first page takes a moment, because VS Code downloads its server. Then open the folder `/work`.

The text after `tkn=` is the password of this editor. Without it, nobody can open the page. The name before `.localhost` keeps its cookies apart from those of your other VMs.

Keep the shell running `code serve-web` open while you use the editor.

## 2. With Remote-SSH

> [!WARNING]
> VS Code trusts the machine that it connects to. An agent who controls the VM can use that to run commands on your host. Use this way only when you trust what runs in the VM, and never to look at what a suspicious agent did.

1. Put the instance in the background, so that VS Code can reconnect: `caspian start main`.
2. In VS Code, install the extension *Remote - SSH*.
3. Choose *Remote-SSH: Connect to Host…* and enter `hello.main.caspian`.
4. Open the folder `/work`.

This needs the line in `~/.ssh/config` that `caspian setup` offers. `caspian doctor` says when it is missing.

Other editors with SSH work in the same way: the name is `hello.main.caspian`, and no password or key is needed.

## 3. When an editor loses its terminals

A window that reloads closes its connection for a moment. When that was the last connection, the instance stops and starts again, and the terminals end. `caspian start main` prevents it.
