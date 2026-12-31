// Releases: where they are published, and `caspian self-update`.
//
// A signed checksums file vouches for every file of a release, and [Update] installs a new
// version's components before it replaces the binary.
//
// Key responsibilities:
//
//   - Sources: the releases on GitHub ([DefaultSource]) or a local release folder ([LocalSource]),
//     with every download bounded.
//   - Verification: the checksums file's Ed25519 signature, checked with the built-in release key,
//     then each file's checksum, and that the files are those of the version that was asked for.
//   - Update: installs the new manifest's missing components, then downloads, checks and renames
//     the new binary over the running one; never an older version than the running one; a package
//     manager's binary is left to it.

package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"caspian/internal/state"
)

// embeddedReleaseKey is release-key.pub: the public half of the key that
// signs releases (Ed25519, base64). Only the maintainers who make releases
// have the private half. scripts/release.py checks each release with this file.
//
//go:embed release-key.pub
var embeddedReleaseKey string

// releaseKeyBase64 is the key self-update checks signatures with; tests
// replace it. Without one, self-update refuses to install anything.
var releaseKeyBase64 = strings.TrimSpace(embeddedReleaseKey)

// Checksums and Signature are the release files that vouch for the others:
// "<sha256>  <file>" lines, and the Ed25519 signature of that file.
const (
	Checksums = "SHA256SUMS"
	Signature = "SHA256SUMS.sig"
)

// ManifestFile is the release file that holds the release's manifest.
const ManifestFile = "manifest.json"

// Source is where releases are published.
type Source struct {
	// Files is the URL of a release's files; "{version}" and "{file}" are
	// replaced.
	Files string
	// Components is the URL of a component's files; "{name}", "{version}"
	// and "{file}" are replaced. Each component version is published once and
	// shared by the releases that use it.
	Components string
	// Latest is the URL of the latest release's file [VersionFile].
	Latest string
	// Client makes the requests; nil means http.DefaultClient.
	Client *http.Client
}

// open requests one file of a release.
func (s *Source) open(ctx context.Context, version, file string) (io.ReadCloser, error) {
	return s.get(ctx, fill(s.Files, "", version, file))
}

// openComponent requests one file of a component version. The initramfs is a
// file of the release: every release builds it, and it has the release's
// version.
func (s *Source) openComponent(ctx context.Context, c Component, file string) (io.ReadCloser, error) {
	if c.Name == "initramfs" {
		return s.open(ctx, c.Version, file)
	}
	return s.get(ctx, fill(s.Components, c.Name, c.Version, file))
}

// fill replaces the placeholders of a URL template.
func fill(template, name, version, file string) string {
	return strings.NewReplacer("{name}", url.PathEscape(name), "{version}", url.PathEscape(version),
		"{file}", url.PathEscape(file)).Replace(template)
}

// get makes one GET request and returns the body of a successful answer.
func (s *Source) get(ctx context.Context, address string) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	client := http.DefaultClient
	if s.Client != nil {
		client = s.Client
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		return nil, fmt.Errorf("%s: %s", address, response.Status)
	}
	return &cappedBody{ReadCloser: response.Body, left: maxDownload, address: address}, nil
}

// maxDownload bounds one download, far above Caspian's largest component:
// a tampered server that sends without end cannot fill the disk before the
// checksum would refuse it.
const maxDownload = 2 << 30

// cappedBody is a download's body that fails past maxDownload bytes.
type cappedBody struct {
	io.ReadCloser
	left    int64
	address string
}

// Read reads the body, failing once it is longer than the bound.
func (b *cappedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, fmt.Errorf("%s: longer than %d bytes", b.address, int64(maxDownload))
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

// readAll reads a small file of a release.
func (s *Source) readAll(ctx context.Context, version, file string) ([]byte, error) {
	body, err := s.open(ctx, version, file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return io.ReadAll(io.LimitReader(body, 1<<20))
}

// LatestVersion asks the source for the latest release's version.
func (s *Source) LatestVersion(ctx context.Context) (string, error) {
	body, err := s.get(ctx, s.Latest)
	if err != nil {
		return "", fmt.Errorf("find the latest release: %w", err)
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(data))
	if !versionForm.MatchString(version) {
		return "", fmt.Errorf("the latest release has an unexpected version %q", version)
	}
	return version, nil
}

// signedChecksums downloads a release's checksums file, checks its signature
// with the release key and returns the checksum of each file.
func (s *Source) signedChecksums(ctx context.Context, version string) (map[string]string, error) {
	key, err := releaseKey()
	if err != nil {
		return nil, err
	}
	sums, err := s.readAll(ctx, version, Checksums)
	if err != nil {
		return nil, err
	}
	signature, err := s.readAll(ctx, version, Signature)
	if err != nil {
		return nil, err
	}
	if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature))); err == nil {
		signature = decoded
	}
	if !ed25519.Verify(key, sums, signature) {
		return nil, fmt.Errorf("release %s: the signature of %s does not match; nothing was installed", version, Checksums)
	}
	return parseChecksums(sums)
}

// releaseKey returns the built-in public key of releases.
func releaseKey() (ed25519.PublicKey, error) {
	if releaseKeyBase64 == "" {
		return nil, errors.New("this build has no release key, so it cannot verify a release; " +
			"install a release build of Caspian")
	}
	key, err := base64.StdEncoding.DecodeString(releaseKeyBase64)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("the built-in release key is not a valid Ed25519 public key")
	}
	return key, nil
}

// parseChecksums reads "<sha256>  <file>" lines.
func parseChecksums(data []byte) (map[string]string, error) {
	sums := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		sum, file, ok := strings.Cut(scanner.Text(), "  ")
		if !ok || len(sum) != 64 {
			return nil, fmt.Errorf("%s: unexpected line %q", Checksums, scanner.Text())
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("%s: unexpected line %q", Checksums, scanner.Text())
		}
		sums[strings.TrimPrefix(file, "*")] = sum
	}
	return sums, scanner.Err()
}

// BinaryName is the release file of the caspian binary for this machine.
func BinaryName() string {
	name := "caspian-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// Result describes what Update did.
type Result struct {
	// From and To are the versions before and after.
	From, To string
	// Older is true when the latest release is older than the version that
	// runs, such as a release candidate, which then stays.
	Older bool
	// Replaced is false when Caspian was already current or newer, or when it
	// was installed by a package manager and only reports the new version.
	Replaced bool
}

// Update installs the latest release, unless the running version is newer: it checks the signature of the
// release's checksums, downloads and verifies the new manifest, installs the
// components it names that are missing, downloads and verifies the new
// binary, and only then replaces the running one at exe.
func Update(ctx context.Context, home state.Home, src *Source, current, exe string,
	progress io.Writer) (Result, error) {
	latest, err := src.LatestVersion(ctx)
	if err != nil {
		return Result{}, err
	}
	result := Result{From: current, To: latest}
	if latest == current {
		return result, nil
	}
	if olderVersion(latest, current) {
		result.Older = true
		return result, nil
	}
	if managedByPackageManager(exe) {
		return result, nil
	}
	sums, err := src.signedChecksums(ctx, latest)
	if err != nil {
		return result, err
	}
	data, err := src.readAll(ctx, latest, ManifestFile)
	if err != nil {
		return result, err
	}
	if err := checkSum(sums, ManifestFile, data); err != nil {
		return result, err
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return result, err
	}
	// The signature says that the files are Caspian's, not which release they
	// are: without this check, a server could pass off an old release, with
	// its known weaknesses, as a new one.
	if manifest.Version != latest {
		return result, fmt.Errorf("release %s: its files are those of version %q; nothing was installed",
			latest, manifest.Version)
	}
	if err := Ensure(ctx, home, src, manifest, progress); err != nil {
		return result, err
	}
	if err := replaceBinary(ctx, src, latest, sums, exe, progress); err != nil {
		return result, err
	}
	result.Replaced = true
	return result, nil
}

// checkSum compares data with its line in the checksums file.
func checkSum(sums map[string]string, file string, data []byte) error {
	want, ok := sums[file]
	if !ok {
		return fmt.Errorf("%s is not in %s", file, Checksums)
	}
	if got := sha256Hex(data); got != want {
		return fmt.Errorf("%s: checksum mismatch", file)
	}
	return nil
}

// replaceBinary downloads the new binary next to exe, checks it and renames
// it over exe, which works on a running program on Linux and macOS.
func replaceBinary(ctx context.Context, src *Source, version string, sums map[string]string, exe string,
	progress io.Writer) error {
	name := BinaryName()
	_, _ = fmt.Fprintf(progress, "downloading %s %s\n", name, version)
	body, err := src.open(ctx, version, name)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".caspian-update-*")
	if err != nil {
		return fmt.Errorf("cannot write next to %s: %w", exe, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	sum, err := writeSparse(tmp, body)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if want, ok := sums[name]; !ok || sum != want {
		return fmt.Errorf("%s: checksum mismatch or not in %s; nothing was replaced", name, Checksums)
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), exe)
}

// managedByPackageManager reports whether exe was installed by a package
// manager (Homebrew, a distribution package, Nix), which updates it instead.
func managedByPackageManager(exe string) bool {
	for _, prefix := range []string{"/usr/bin/", "/nix/store/", "/opt/homebrew/", "/usr/local/Cellar/"} {
		if strings.HasPrefix(exe, prefix) {
			return true
		}
	}
	return false
}

// Releases and ComponentReleases are the pages of Caspian's releases, and of
// the components' releases, one for each version of a component.
const (
	Releases          = "https://github.com/upilab/caspian/releases"
	ComponentReleases = "https://github.com/upilab/caspian-components/releases"
)

// DefaultSource is where Caspian's releases are published. GitHub leads
// "latest" to the newest release that is not a pre-release. A file of the
// release says its version, and not GitHub's API, which answers an address
// only 60 times an hour.
func DefaultSource() *Source {
	return &Source{
		Files:      Releases + "/download/v{version}/{file}",
		Components: ComponentReleases + "/download/{name}-{version}/{file}",
		Latest:     Releases + "/latest/download/" + VersionFile,
	}
}

// VersionFile is the release file that holds the release's version.
const VersionFile = "VERSION"

// LocalSource reads the components of a local build from its release folder,
// as `scripts/build.py` builds it: the release's files at the top,
// the initramfs among them, and each other component in
// components/<name>/<version>/. `caspian setup` installs from it, and checks
// each component against the checksums in its own binary, as for a download.
func LocalSource(dir string) (*Source, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	transport := http.NewFileTransport(http.Dir(abs))
	return &Source{
		Files:      "file:///{file}",
		Components: "file:///components/{name}/{version}/{file}",
		Client:     &http.Client{Transport: transport},
	}, nil
}

// IsReleaseFolder reports whether dir holds a local release with its
// components, such as the folder a release's binary was unpacked from.
func IsReleaseFolder(dir string) bool {
	for _, name := range []string{VersionFile, ManifestFile, Checksums, "components"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// sha256Hex returns the SHA-256 of data in hexadecimal.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
