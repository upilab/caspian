[Home](../../README.md) > [Understand Caspian](../understand.md) > Instance lifecycle

# Instance lifecycle

An instance is a VM of your project. Most projects have a single instance, called `main`. An instance is either stopped or running:

![caspian create makes a stopped instance, which keeps its disks and uses no memory. It runs when you open a connection or run caspian start. It stops again when the last connection closes and it is not in the background.](../images/instance_life.drawio.png)

## 1. Start and stop

An instance starts when you connect to it, for example with `caspian shell`. This takes about a second. It stops when the last connection closes. These count as connections:

- a shell, or an SSH or editor session
- a folder that is mounted with `caspian fs mount`
- a forwarded port while something uses it. A port cannot start a stopped instance

A stopped instance uses no memory.

## 2. Keep an instance running

To keep an instance running without a connection, start it in the background:

```sh
caspian start main
```

It then runs until you stop it with `caspian stop main`. A terminal that you close is still lost: you cannot reconnect to it.

`caspian status` shows `bg` for an instance in the background, and `+2` for an instance with two connections.

> [!TIP]
> An editor closes its connection for a moment when it reloads. If this was the only connection, the instance stops and the editor loses its terminals. In the background, the instance keeps running.

## 3. Stop an instance that is in use

`caspian stop` does not interrupt open connections. It lists them, and the instance stops when the last one closes:

```text
    Stopping  personal.hello.main  when 1 connection closes: shell
```

To close all connections and stop the instance immediately, run `caspian stop --now main`.

## 4. What is kept

| Command | `/work` and your home directory | Everything else, such as installed packages | Running programs |
|---|---|---|---|
| `caspian stop`, `caspian restart` | Kept | Kept | Ended |
| `caspian recreate` | Kept | Reset to the image | Ended |
| `caspian rm` | Deleted | Deleted | Ended |

Shared folders are on your machine, so these commands do not affect them.

If all instances need a package, add it to the [Containerfile](../configuration/tools.md#2-packages). A package that you install by hand is gone after `caspian recreate`.

> [!CAUTION]
> `caspian rm` deletes `/work`. Push or copy your work first.
