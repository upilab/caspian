#!/bin/sh
# Checks, inside a built image, what Caspian relies on, and prints what is
# missing, separated by "; ". The guest runs it with the image's /bin/sh after
# each build.
missing=""
lack() { missing="${missing}${missing:+; }$1"; }
PATH="/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
command -v sshd >/dev/null || lack "sshd (openssh-server)"
command -v update-ca-certificates >/dev/null || lack "update-ca-certificates (ca-certificates)"
home="$(getent passwd dev | cut -d: -f6)"
if [ "$home" != /home/dev ] || [ ! -d /home/dev ]; then
    lack "a dev user with the home /home/dev"
elif ! command -v sudo >/dev/null; then
    lack "sudo"
elif ! sudo -n -l -U dev 2>/dev/null | grep -q "NOPASSWD: ALL"; then
    lack "passwordless sudo for dev"
fi
printf "%s" "$missing"
