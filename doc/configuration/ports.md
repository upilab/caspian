[Home](../../README.md) > [Configuration](../configuration.md) > Open a port of the VM

# Open a port of the VM

Use this page to open a web server of the VM in the browser of the host, such as the page that the agent builds.

1. Name the port of the VM in `caspian.yaml`:

   ```yaml
   services:
     web:
       network:
         ports:
           8000: auto
   ```

2. **On the host**, apply the change. Caspian chooses a free port on the host, and prints it:

   ```sh
   caspian restart main
   ```

   ```text
        Started  personal.hello.main  personal/hello:2 · ssh hello.main.caspian · in the background, until caspian stop
      Forwarded  port 8000  to 127.0.0.1:45579
   ```

3. **Inside the VM**, start your application on port `8000`. Forwarding does not start a server. Caspian connects to `127.0.0.1` in the VM. Your application can listen on loopback alone. If it listens only on another address, it will not receive these connections.

4. **Back on the host**, open the address Caspian printed, here `http://127.0.0.1:45579`.

<!-- markdownlint-disable-next-line MD033 -->
<details><summary>Test forwarding without your own application</summary>

**Inside the VM**, run:

```sh
sudo apt-get update
sudo apt-get install -y python3
mkdir -p /work/web-test
cd /work/web-test
echo 'Hello from Caspian' > index.html
python3 -m http.server 8000 --bind 127.0.0.1
```

Leave the server running. **On the host**, open the address Caspian printed. You should see *Hello from Caspian*. Press Ctrl-C in the VM to stop the server.

</details>

The number on the host changes with each start. `caspian status main` shows the current one.

## 1. Keep the same port on the host

A fixed port belongs to one instance, because two cannot use the same:

```yaml
instances:
  main:
    services:
      web:
        network:
          ports:
            8000: 8000
```

`caspian start` refuses when another program uses the port.

## 2. From another computer

Caspian listens on the host only, at `127.0.0.1`. When the host is a server, open the port through SSH, from your own computer:

```sh
ssh -L 8000:127.0.0.1:45579 <server>
```

Then open `http://127.0.0.1:8000` there.

## 3. What it opens

> [!WARNING]
> A page from the VM runs in the browser of the host. It can reach the internet and your network without Caspian's rules. Open only what you would open from the internet.

- **Other users and programs of the host** can connect to the port too.
- **Pages of two VMs share their cookies,** because both are at `127.0.0.1`. To keep them apart, use a name of your choice before `.localhost`, such as `http://hello.localhost:45579`.
- **A browser tab that is open keeps the instance running** while it uses the port.
