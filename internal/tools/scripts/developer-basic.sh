# developer-basic: the everyday tools of a developer, from the system's
# packages: Git, Vim, nano, less, curl, wget, ps and top, bash completion, and
# the network tools. module.developer.basic adds it.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="Everyday developer tools (git, vim, curl, network checks)"
# It is only what it depends on: no command of its own.
tool_command=
depends="git vim nano less curl wget ps bash-completion $network_tools"

install() {
    return 0
}

main "$@"
