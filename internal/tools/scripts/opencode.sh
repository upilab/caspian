# opencode: OpenCode, from its own install script, which puts the program in
# ~/.opencode/bin; a link in ~/.local/bin puts it on PATH instead of letting
# the script change the shell's files.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="OpenCode coding agent"
# Agents work in Git repositories, and check the network.
depends="git $network_tools"
install_depends="curl update-ca-certificates tar bash"

install() {
    run_script bash https://opencode.ai/install --no-modify-path
    mkdir -p "$bin_dir"
    ln -sf "$HOME/.opencode/bin/opencode" "$bin_dir/opencode"
}

main "$@"
