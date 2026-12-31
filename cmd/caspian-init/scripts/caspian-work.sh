# Written by Caspian at boot: interactive logins start in /work, where the
# code and AGENTS.md are, a terminal the image does not describe, such as
# kitty's, falls back to xterm-256color, and an interactive login on a terminal
# shows Caspian's welcome, unless ~/.hushlogin turns it off.
# shellcheck shell=sh
# shellcheck disable=SC2164 # a failed cd leaves the login in the home, as it should
case $- in *i*) [ "$PWD" = "$HOME" ] && [ -d /work ] && cd /work ;; esac
if [ -n "$TERM" ] && command -v infocmp >/dev/null && ! infocmp "$TERM" >/dev/null 2>&1; then
    export TERM=xterm-256color
fi
case $- in *i*)
    if [ -t 1 ] && [ ! -e "$HOME/.hushlogin" ] && command -v caspian-guest >/dev/null; then
        caspian-guest motd
    fi
    ;;
esac
