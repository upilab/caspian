# claude-code: Anthropic's Claude Code, from its own install script, as its
# documentation says. It starts without its login screen, since the VM gets
# its credential from a Caspian service, and reads Caspian's /work/AGENTS.md
# beside a repository's CLAUDE.md, which would otherwise hide it.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="Anthropic's Claude Code"
tool_command=claude
pins=yes
# Agents work in Git repositories, and check the network.
depends="git $network_tools"
install_depends="curl update-ca-certificates bash jq"

install() {
    # Written before the installer, which keeps them.
    json_set "$HOME/.claude.json" .hasCompletedOnboarding true
    json_default "$HOME/.claude.json" .theme '"dark-ansi"'
    json_set "$HOME/.claude/settings.json" '.pluginConfigs["agents-md@builtin"].options.instructionFiles' \
        '"claude-md-and-agents-md"'
    # shellcheck disable=SC2086 # no argument without a version
    run_script bash https://claude.ai/install.sh $version
}

main "$@"
