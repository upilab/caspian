# shellcheck shell=bash disable=SC2034
# The upstream sources of the kernel component, which build.sh downloads and
# checks. A change here changes the component's inputs, so the next release
# needs `scripts/release.py --rebuild kernel`.

kernel_version="7.2.15"
kernel_sha256="d0f6b1d7324c937ccaeb5c4ca7084bfcf71db2edb3e2d3a31f0ad83a681809ab"
# Cloud Hypervisor's guest config, branch ch-7.2.8 of github.com/cloud-hypervisor/linux.
base_commit="639d0886248cd90799b0b590f7a62a1a3565a815"
base_sha256="3e665b1b69e3376063bc9f9d56cbcfd504b0655226eca96ccd8d152c2bfa4af0"
