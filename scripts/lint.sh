#!/usr/bin/env bash
# Runs the pipeline's linters and formatter checks locally, on the files Git
# tracks, so a commit that passes here passes the pipeline's lint stage.
# Needs golangci-lint, ruff, shellcheck, shfmt and markdownlint-cli2 on PATH,
# in the versions that CONTRIBUTING.md names.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

echo "== Go"
golangci-lint fmt --diff
golangci-lint run

echo "== Python"
mapfile -t python_files < <(git ls-files '*.py')
if ((${#python_files[@]})); then
    ruff check "${python_files[@]}"
    ruff format --check "${python_files[@]}"
fi

echo "== Shell"
# Shell scripts end in .sh, except the ones installed as commands in images.
mapfile -t shell_files < <(git ls-files '*.sh' 'internal/image/base/scripts/*')
if ((${#shell_files[@]})); then
    shellcheck -x "${shell_files[@]}"
    shfmt --diff "${shell_files[@]}"
fi

echo "== Markdown"
git ls-files -z '*.md' | xargs -0 markdownlint-cli2

echo "All checks passed."
