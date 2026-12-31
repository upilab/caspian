# pi: a Node.js program, installed with npm into ~/.local. Node.js is a system
# package, so after `caspian recreate` it may be gone while pi stays in the
# home: status checks what pi depends on too, and install brings it back.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="pi coding agent"
# Agents work in Git repositories, and check the network.
depends="git $network_tools node"
install_depends="npm"

install() {
    npm config set prefix "$HOME/.local"
    mkdir -p "$bin_dir"
    # A cache of its own, deleted after, keeps npm's downloads (50 MB) out of
    # the home.
    cache=$(mktemp -d)
    npm install --global --no-fund --no-audit --cache "$cache" @earendil-works/pi-coding-agent || {
        rm -rf "$cache"
        fail "npm could not install pi"
    }
    rm -rf "$cache"
}

main "$@"
