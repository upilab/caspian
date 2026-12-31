#!/usr/bin/env bash
# Runs Go tests on the test machine, where /dev/kvm exists. It copies the
# working tree there (only files Git tracks or would track, so the ignored
# credential files never leave this machine) and runs `go test` on it.
#
# Usage: scripts/test-on-machine.sh [go test arguments]   (default: ./test/...)
# For example: scripts/test-on-machine.sh -v -timeout 30m -run TestImage ./test/
# TEST_MACHINE comes from the environment, or from the .env file at the
# repository root.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

if [[ -f .env ]]; then
    # shellcheck source=/dev/null
    source .env
fi
: "${TEST_MACHINE:?set TEST_MACHINE (see \"The test machine\" in CONTRIBUTING.md)}"

# One copy per branch, so tests of different branches do not mix.
branch="$(git rev-parse --abbrev-ref HEAD)"
remote_dir="caspian-test/${branch//\//_}"

if (($# == 0)); then
    set -- ./test/...
fi

echo "Copying the working tree to ${TEST_MACHINE}:${remote_dir}"
# shellcheck disable=SC2029 # remote_dir is meant to expand on this side
git ls-files -z --cached --others --exclude-standard \
    | tar --null --files-from=- -cf - \
    | ssh "$TEST_MACHINE" "rm -rf '${remote_dir}' && mkdir -p '${remote_dir}' && tar -xf - -C '${remote_dir}'"

echo "Running go test $* on ${TEST_MACHINE}"
# The KVM tests take the prebuilt components (kernel, builder disk, Cloud
# Hypervisor, mke2fs) from ~/caspian-components on the test machine (see
# test/image_test.go), the test tokens from the host-side secrets file
# ~/caspian-work/secrets/test_tokens there, which never enters a VM, and share
# the build cache in ~/caspian-test-cache, so most tests build from it. Their
# files go to ~/caspian-test-tmp on the disk: /tmp there is a tmpfs, in RAM.
# shellcheck disable=SC2029 # the arguments are meant to expand on this side
ssh "$TEST_MACHINE" "cd '${remote_dir}' && export CASPIAN_COMPONENTS=\"\${CASPIAN_COMPONENTS:-\$HOME/caspian-components}\" &&
    export CASPIAN_TEST_SECRETS=\"\${CASPIAN_TEST_SECRETS:-\$HOME/caspian-work/secrets/test_tokens}\" &&
    export CASPIAN_TEST_CACHE=\"\${CASPIAN_TEST_CACHE:-\$HOME/caspian-test-cache}\" &&
    mkdir -p \$HOME/caspian-test-tmp && export TMPDIR=\$HOME/caspian-test-tmp &&
    go test $(printf '%q ' "$@")"
