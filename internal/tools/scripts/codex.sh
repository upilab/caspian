# codex: OpenAI's Codex, the native program from its latest release on
# GitHub, as its documentation says: one file in an archive named after the
# platform.
# shellcheck shell=sh
# shellcheck source-path=SCRIPTDIR source=base.sh
. "${CASPIAN_BASE:-$(dirname "$0")/base.sh}"

description="OpenAI's Codex CLI"
# Agents work in Git repositories, and check the network.
depends="git $network_tools"
install_depends="curl update-ca-certificates tar"

install() {
    case "$(uname -m)" in
        x86_64) arch=x86_64 ;;
        aarch64 | arm64) arch=aarch64 ;;
        *) fail "Codex has no release for $(uname -m)" ;;
    esac
    target="codex-$arch-unknown-linux-musl"
    work=$(mktemp -d)
    download "https://github.com/openai/codex/releases/latest/download/$target.tar.gz" "$work/codex.tar.gz"
    tar -xzf "$work/codex.tar.gz" -C "$work" || fail "could not unpack $target.tar.gz"
    mkdir -p "$bin_dir"
    command install -m 755 "$work/$target" "$bin_dir/codex"
    rm -rf "$work"
}

main "$@"
