# base.sh: what every tool script of caspian-guest uses, so that each script
# holds only what is particular to its tool.
#
# caspian-guest runs a tool's script as `sh <script> <command>`, with the
# command install, update, status, depends or description, in the user's home,
# with CASPIAN_TOOL (the tool's name), CASPIAN_TOOL_VERSION (the version that
# the configuration pins, or nothing) and CASPIAN_BASE (this file) in the
# environment. When run directly (`sh ~/.caspian-guest/tools/<tool>.sh ...`),
# the script falls back to base.sh beside it and derives the tool name from
# its filename. A script loads this file and sets
#
#   description      a short line that says what the tool is, for `tools list`
#   depends          the commands the tool runs with, such as git
#   install_depends  the commands only its install uses, such as curl or jq
#   tool_command     the tool's command, when its name is not the tool's
#   pins=yes         when its installer can install a chosen version, $version
#
# then defines install and, when they differ from the defaults here, update
# and status, and ends with `main "$@"`.
#
# Tools never depend on each other: a set of commands that several tools use
# is a variable here, such as network_tools. caspian-guest installs what the
# tools of a round depend on first, with one run of the package manager, and
# cleans its caches after the round's last tool; the dependencies stay
# installed.
#
# The scripts are POSIX sh: they run in images that Caspian does not control.
# They name the commands they need, never a package manager, so that other
# systems can be added here.
# shellcheck shell=sh

tool=${CASPIAN_TOOL:-$(basename "$0" .sh)}
version=${CASPIAN_TOOL_VERSION:-}
description=
tool_command=$tool
pins=no
depends=
install_depends=

# network_tools check the network against the VM's allow rules: its addresses
# and routes, a TCP connection, and a name. Every AI tool and developer-basic
# depend on them.
# shellcheck disable=SC2034 # used by the tools' scripts
network_tools="ip nc dig"

# The tools' programs go to ~/.local/bin, which is on PATH here even where the
# system's login files do not add it.
bin_dir="$HOME/.local/bin"
PATH="$bin_dir:$PATH"
export PATH

# log writes a line about the tool.
log() {
    printf '%s: %s\n' "$tool" "$*" >&2
}

# fail writes a line about the tool and stops the script.
fail() {
    log "$*"
    exit 1
}

# have reports whether every command given is on PATH; bash-completion, which
# has no command, is there when its script is.
have() {
    for name in "$@"; do
        case "$name" in
            bash-completion) [ -e /usr/share/bash-completion/bash_completion ] || return 1 ;;
            *) command -v "$name" >/dev/null 2>&1 || return 1 ;;
        esac
    done
}

# as_root runs a command as root: directly for root, with sudo otherwise.
as_root() {
    if [ "$(id -u)" = 0 ]; then
        "$@"
    else
        sudo -n "$@"
    fi
}

# package_manager prints the system's package manager that this file
# supports, or nothing.
package_manager() {
    if have apt-get; then
        echo apt
    fi
}

# package_of prints the package that has a command, for a package manager.
# By default the package has the command's name.
package_of() {
    case "$1:$2" in
        apt:dig) echo bind9-dnsutils ;;
        apt:ip) echo iproute2 ;;
        apt:nc) echo netcat-openbsd ;;
        apt:node) echo nodejs ;;
        apt:ps) echo procps ;;
        apt:update-ca-certificates) echo ca-certificates ;;
        *) echo "$2" ;;
    esac
}

# missing prints the packages of the commands given that are missing, each
# once, on one line.
missing() {
    manager=$(package_manager)
    missing=
    for name in "$@"; do
        have "$name" && continue
        package=$(package_of "$manager" "$name")
        case " $missing " in
            *" $package "*) ;;
            *) missing="${missing:+$missing }$package" ;;
        esac
    done
    echo "$missing"
}

# packages installs packages by their names with the system's package
# manager, and leaves its caches for clean.
packages() {
    case "$(package_manager)" in
        apt)
            { as_root apt-get update -q \
                && as_root env DEBIAN_FRONTEND=noninteractive apt-get install -y -q --no-install-recommends "$@"; } \
                || fail "could not install $*"
            ;;
        *)
            fail "needs $*, and caspian-guest cannot install packages on this system: install them in the Containerfile"
            ;;
    esac
}

# clean removes the package manager's caches, which packages leaves.
clean() {
    case "$(package_manager)" in
        apt) as_root sh -c 'apt-get clean && rm -rf /var/lib/apt/lists/*' || fail "could not clean apt-get's caches" ;;
    esac
}

# needs installs the packages of the commands given that are missing, and
# cleans after, for a script that needs more than its depends; caspian-guest
# installs those of depends and install_depends before install.
needs() {
    packages=$(missing "$@")
    [ -n "$packages" ] || return 0
    log "installing $packages"
    # shellcheck disable=SC2086 # one word per package
    packages $packages
    clean
}

# download fetches a URL into a file.
download() {
    have curl || fail "download needs curl: add it to install_depends"
    curl -fsSL --retry 3 -o "$2" "$1" || fail "could not download $1"
}

# run_script downloads an install script and runs it with a shell, with the
# arguments that follow: run_script <shell> <url> [argument...]. It is
# downloaded first, so that a failed download is not an empty script that
# succeeds.
run_script() {
    shell=$1
    url=$2
    shift 2
    script=$(mktemp)
    download "$url" "$script"
    "$shell" "$script" "$@" || {
        rm -f "$script"
        fail "$url failed"
    }
    rm -f "$script"
}

# json_set sets a property of a JSON file, which it creates when missing, and
# keeps the others: json_set <file> <jq path> <JSON value>.
json_set() {
    have jq || fail "json_set needs jq: add it to install_depends"
    mkdir -p "$(dirname "$1")"
    [ -s "$1" ] || echo '{}' >"$1"
    updated=$(jq --argjson value "$3" "$2 = \$value" "$1") || fail "could not set $2 in $1"
    printf '%s\n' "$updated" >"$1"
}

# json_default sets a property of a JSON file only when it has none yet, so a
# choice of the user's stays: json_default <file> <jq path> <JSON value>.
json_default() {
    have jq || fail "json_default needs jq: add it to install_depends"
    if [ -s "$1" ] && [ "$(jq "$2 != null" "$1")" = true ]; then
        return 0
    fi
    json_set "$@"
}

# install is what each script defines.
install() {
    fail "the script defines no install"
}

# update installs the tool again, which brings its latest version.
update() {
    install
}

# status succeeds when the tool is installed and can run: its command and the
# commands it depends on are there.
status() {
    # shellcheck disable=SC2086 # one word per command; a tool may have none
    have $tool_command $depends
}

# main runs the command that caspian-guest gives; depends prints the commands
# that the tool and its install use, and description prints what the tool is.
main() {
    command=${1:-}
    case "$command" in
        install | update | status) ;;
        depends)
            # shellcheck disable=SC2086 # one word per command
            echo $depends $install_depends
            return 0
            ;;
        description)
            printf '%s\n' "$description"
            return 0
            ;;
        *) fail "unknown command ${command:-(none)}: caspian-guest runs install, update, status, depends or description" ;;
    esac
    if [ -n "$version" ] && [ "$pins" != yes ] && [ "$command" != status ]; then
        fail "cannot install a chosen version: remove the version from the options of $tool in the configuration"
    fi
    "$command"
}
