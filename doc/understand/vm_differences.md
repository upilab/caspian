[Home](../../README.md) > [Understand Caspian](../understand.md) > Differences from your machine

# Differences from your machine

The VM runs a complete Linux system, so most programs work as they do on your machine. This page lists the exceptions, and compares the speed.

## 1. What does not work

| Not available | What you notice | What to do |
|---|---|---|
| Docker, and Podman with `sudo` | Containers do not start, because the VM has no network bridge. Podman says `create bridge: … Operation not supported` | Use [Podman](../configuration/tools.md#2-packages) without `sudo`. Its containers run, reach what the VM reaches, and publish ports |
| systemd | `systemctl` is missing | Run `sudo service <name> start`, or [start the service with the VM](../configuration/tools.md#3-a-service-at-every-start) |
| UDP, except for DNS | HTTP/3 and most VPNs do not connect | Nothing for HTTP/3: programs use TCP instead. Run a VPN on your machine, not in the VM |
| `ping` | It gets no answer | Test a server with `curl` |
| IPv6 | A server that listens on `[::]` does not start | Let it listen on `0.0.0.0` |
| Git over SSH | The login fails | Use `https://` addresses |
| WebSockets to a service with a token | Caspian refuses the connection | Use the HTTP API of the service, if it has one |
| Programs for other processors | `Exec format error` | Install the version for x86-64 (`amd64`) |

Caspian keeps tokens on your machine only for HTTP services. If a program needs a database password, the password must be in the VM. Use one that gives access to nothing else.

## 2. Performance

| | Compared with your machine |
|---|---|
| Programs and builds in `/work` | A test build took about 6 % longer |
| Small files in `/work` | About the same speed |
| Large files in `/work` | 60 to 90 % of the speed |
| Many small files in a shared folder | 5 to 30 % of the speed. Keep your code in `/work` |
| New network connections | About 1 ms slower |
| Downloads | More than 2 Gbit/s are possible |

An instance starts in about a second. While it is idle, it uses about 300 MB of memory and 0.1 % of one CPU. It can be slower for a short time after it starts, or after it gave memory to another VM.
