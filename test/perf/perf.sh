#!/usr/bin/env bash
# The performance measurements: the same script runs on the host and inside
# an instance, and --compare puts the two side by side. It measures a
# folder's disk (one big file written twice and read, many
# small files) and the network (one big download, many small requests). It
# needs bash, curl and python3, which the example image has.
#
# Usage:
#   perf.sh [--disk-only] <folder> [<folder> ...] > results.txt    measure each folder, then the network
#   perf.sh --compare host.txt vm.txt                 the VM's results as a share of the host's
set -euo pipefail

# The big download: Ubuntu's cloud image, about 600 MB (cdn.kernel.org
# rate-limited the earlier runs).
big_url="https://cloud-images.ubuntu.com/noble/current/noble-server-cloudimg-amd64.img"
# The small requests: npm registry metadata of 100 packages, 2 to 50 KB each,
# in two forms each, so 200 requests.
packages="react lodash express chalk commander debug axios moment uuid semver glob minimist yargs tslib
rxjs async bluebird underscore request fs-extra mkdirp rimraf colors inquirer jquery vue webpack typescript
prettier eslint dotenv body-parser cors morgan mongoose redis jsonwebtoken bcrypt socket.io ws classnames
prop-types redux react-dom next nuxt jest mocha chai sinon supertest nodemon pm2 cross-env concurrently
babel-loader css-loader style-loader sass less postcss autoprefixer rollup vite esbuild zod yup joi
date-fns dayjs ramda immutable mobx graphql apollo-server knex sequelize pg mysql2 sqlite3 ioredis
nodemailer handlebars ejs pug marked cheerio puppeteer playwright sharp multer formidable compression
helmet passport bcryptjs"

# results prints one result line: name, value, unit.
result() { printf '%-28s %12s  %s\n' "$1" "$2" "$3"; }

# disk measures one folder: a big file, and many small files.
disk() {
    local folder="$1" tag="$2"
    mkdir -p "$folder"
    # The big file: written twice (the first time the disk allocates its
    # blocks, the second time they exist) and read once. Python, with
    # page-aligned buffers: uutils dd's buffers are not aligned, which disks
    # such as virtio's refuse for direct I/O. Where the file system refuses
    # direct I/O (virtiofs may), the file's cache is dropped before reading.
    python3 - "$folder/perf-big.bin" "$tag" <<'PY'
import mmap, os, sys, time
path, tag = sys.argv[1], sys.argv[2]
size, block = 2 << 30, 1 << 20
buf = mmap.mmap(-1, block)
buf.write(os.urandom(block))
def open_file(flags):
    try:
        return os.open(path, flags | os.O_DIRECT, 0o644), "direct I/O"
    except OSError:
        return os.open(path, flags, 0o644), "cached I/O, cache dropped"
def write(name):
    fd, how = open_file(os.O_WRONLY | os.O_CREAT)
    start = time.monotonic()
    for _ in range(size // block):
        os.writev(fd, [buf])
    os.fsync(fd)
    seconds = time.monotonic() - start
    os.close(fd)
    print(f"{tag + '-' + name:<28} {size / seconds / 1e6:12.0f}  MB/s ({how})")
def read():
    fd, how = open_file(os.O_RDONLY)
    os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
    start = time.monotonic()
    total = 0
    while (got := os.readv(fd, [buf])) > 0:
        total += got
    seconds = time.monotonic() - start
    os.close(fd)
    print(f"{tag + '-big-read':<28} {total / seconds / 1e6:12.0f}  MB/s ({how})")
if os.path.exists(path):
    os.remove(path)
write("big-write")
write("big-rewrite")
read()
os.remove(path)
PY
    python3 - "$folder/perf-small" "$tag" <<'PY'
import os, shutil, sys, time
root, tag = sys.argv[1], sys.argv[2]
shutil.rmtree(root, ignore_errors=True)
count, size, dirs = 20000, 4096, 200
data = os.urandom(size)
# Two passes: the first may touch memory the VM has not used yet (slow with
# shared folders, whose VMs use shared memory); the second is the warm one
# the targets apply to.
suffix = ""
def phase(name, work):
    start = time.monotonic()
    work()
    label = f"{tag}-small-{name}{suffix}"
    print(f"{label:<28} {count / (time.monotonic() - start):12.0f}  files/s")
def create():
    for d in range(dirs):
        os.makedirs(f"{root}/{d}")
        for f in range(count // dirs):
            with open(f"{root}/{d}/{f}", "wb") as out:
                out.write(data)
def walk():
    for top, _, files in os.walk(root):
        for f in files:
            os.stat(os.path.join(top, f))
def read():
    for top, _, files in os.walk(root):
        for f in files:
            with open(os.path.join(top, f), "rb") as source:
                source.read()
for suffix in ("-cold", ""):
    phase("create", create)
    phase("list", walk)
    phase("read", read)
    phase("delete", lambda: shutil.rmtree(root))
PY
}

# urls prints the small requests' addresses, two per package.
urls() {
    local p
    for p in $packages; do
        echo "https://registry.npmjs.org/$p/latest"
        echo "https://registry.npmjs.org/-/package/$p/dist-tags"
    done
}

# network measures one big download and many small requests.
network() {
    local start seconds speeds
    # Three downloads and their median: a CDN's speed varies from one
    # download to the next.
    speeds="$(for _ in 1 2 3; do curl -sS -o /dev/null -w '%{speed_download}\n' "$big_url"; done)"
    result net-big-download "$(sort -g <<<"$speeds" | sed -n 2p | awk '{printf "%.1f", $1 / 1e6}')" \
        "MB/s (median of 3)"
    start="$(date +%s.%N)"
    urls | while read -r url; do curl -sS -o /dev/null "$url"; done
    seconds="$(awk -v s="$start" -v e="$(date +%s.%N)" 'BEGIN {printf "%.2f", e - s}')"
    result net-small-sequential "$seconds" "s for 200 requests"
    start="$(date +%s.%N)"
    urls | xargs -P 8 -n 1 curl -sS -o /dev/null
    seconds="$(awk -v s="$start" -v e="$(date +%s.%N)" 'BEGIN {printf "%.2f", e - s}')"
    result net-small-parallel-8 "$seconds" "s for 200 requests"
}

# compare prints each result of the VM as a share of the host's: higher is
# better for speeds, lower for times.
compare() {
    python3 - "$1" "$2" <<'PY'
import sys
def load(path):
    rows = {}
    for line in open(path):
        parts = line.split()
        if len(parts) >= 3:
            rows[parts[0]] = (float(parts[1]), " ".join(parts[2:]))
    return rows
host, vm = load(sys.argv[1]), load(sys.argv[2])
print(f"{'measurement':<28} {'host':>10} {'VM':>10}  VM / host")
# work-* and shared-* compare with host-*; net-* with net-*.
for name, (v, unit) in vm.items():
    base = name.split("-", 1)[1] if not name.startswith("net-") else name
    key = name if name.startswith("net-") else "host-" + base
    if key not in host:
        continue
    h = host[key][0]
    print(f"{name:<28} {h:>10g} {v:>10g}  {v / h:7.0%}  {unit}")
PY
}

disk_only=0
if [[ "${1:-}" == "--disk-only" ]]; then
    disk_only=1
    shift
fi
if [[ "${1:-}" == "--compare" ]]; then
    compare "${2:?usage: perf.sh --compare host.txt vm.txt}" "${3:?usage: perf.sh --compare host.txt vm.txt}"
    exit 0
fi
(($# > 0)) || {
    echo "usage: perf.sh <folder> [<folder> ...] | perf.sh --compare host.txt vm.txt" >&2
    exit 2
}
# On the host, a single folder is tagged host; in the VM, /work is tagged work
# and any other folder (a shared folder) shared.
for folder in "$@"; do
    case "$folder" in
        /work*) tag=work ;;
        /cache* | /shared*) tag=shared ;;
        *) tag=host ;;
    esac
    disk "$folder" "$tag"
done
((disk_only)) || network
