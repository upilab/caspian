# agy: Google's Antigravity CLI, from its own install script, as its
# documentation says. It puts the program in ~/.local/bin/agy.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="Google's Antigravity CLI"
# Agents work in Git repositories, and check the network.
depends="git $network_tools"
install_depends="curl update-ca-certificates tar bash"

install() {
    run_script bash https://antigravity.google/cli/install.sh
}

# The install script stops when ~/.local/bin/agy already exists, so update uses
# agy's own updater once it is installed.
update() {
    if have "$tool_command"; then
        agy update || fail "agy update failed"
    else
        install
    fi
}

main "$@"
