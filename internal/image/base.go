// The org's base image, caspian/1/ubuntu:26.04.
//
// A base is Caspian's default definition, carried in the binary, or the org's own in
// ~/.caspian/orgs/<org>/base/; the builder builds it in the org's build cache, and it is never
// downloaded.
//
// Key responsibilities:
//
//   - Definition: writes Caspian's default base, with a generated line, and picks the org's own
//     base when it has one.
//   - Use: finds whether a Containerfile starts FROM the base, and refuses another caspian/ name.
//   - Hash: [InputsHash], the hash a project image is built from, which adds the base's version
//     when the Containerfile starts from it, and the configured tools when it declares their build
//     argument.

package image

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"caspian/internal/config"
	"caspian/internal/protocol"
	"caspian/internal/state"
	"caspian/internal/tools"
)

// defaultBase is Caspian's default base: a Containerfile, and any file it
// copies into the image.
//
//go:embed base
var defaultBase embed.FS

// orgBaseFolder is the folder of an org's own base, in the org's folder.
const orgBaseFolder = "base"

// OrgBase returns the folder of an org's own base definition.
func OrgBase(home state.Home, org string) string { return filepath.Join(home.Org(org), orgBaseFolder) }

// WriteDefaultBase writes Caspian's default base into dir. A generated line,
// when given, goes at the top of each file, after a script's first line.
func WriteDefaultBase(dir, generated string) error {
	return fs.WalkDir(defaultBase, "base", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dir, strings.TrimPrefix(path, "base"))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := defaultBase.ReadFile(path)
		if err != nil {
			return err
		}
		if generated != "" {
			data = withGeneratedLine(data, generated)
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		// Whatever the umask, the files' modes are the ones the image gets.
		return os.Chmod(target, 0o644)
	})
}

// baseSource is the base a build uses: the folder it is built from and its
// version, a hash of that folder.
type baseSource struct {
	dir     string
	version string
	// own is true for the org's own base, false for Caspian's default.
	own bool
	// cleanup removes the default's temporary copy.
	cleanup func()
}

// orgBaseSource returns the org's base: its own folder when it has one, or a
// temporary copy of Caspian's default.
func orgBaseSource(ctx context.Context, home state.Home, org string) (*baseSource, error) {
	dir := OrgBase(home, org)
	if _, err := os.Stat(dir); err == nil {
		if _, err := os.Stat(filepath.Join(dir, "Containerfile")); err != nil {
			return nil, fmt.Errorf("%s has no Containerfile: write one, or delete the folder to use Caspian's default "+
				"base", home.Short(dir))
		}
		hash, err := Hash(ctx, dir)
		if err != nil {
			return nil, err
		}
		return &baseSource{dir: dir, version: hash[:12], own: true, cleanup: func() {}}, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "caspian-base-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	if err := WriteDefaultBase(tmp, ""); err != nil {
		cleanup()
		return nil, err
	}
	hash, err := Hash(ctx, tmp)
	if err != nil {
		cleanup()
		return nil, err
	}
	return &baseSource{dir: tmp, version: hash[:12], cleanup: cleanup}, nil
}

// fromCaspian finds FROM lines that name an image of Caspian's, with or
// without a registry ("FROM caspian/1/ubuntu:26.04 AS tools"); the group is
// the name after "caspian/".
var fromCaspian = regexp.MustCompile(`(?im)^\s*FROM\s+(?:--\S+\s+)*(?:localhost/)?caspian/(\S+)`)

// StartsFromBase reports whether a Containerfile starts from the base,
// BaseImage. Another caspian/ name is refused with the base's name, since
// only Caspian builds images of that name.
func StartsFromBase(containerfile string) (bool, error) {
	data, err := os.ReadFile(containerfile)
	if err != nil {
		return false, err
	}
	found := false
	for _, m := range fromCaspian.FindAllSubmatch(data, -1) {
		if name := "caspian/" + string(m[1]); name != BaseImage {
			return false, fmt.Errorf("%s: Caspian has no base %s; start FROM %s", containerfile, name, BaseImage)
		}
		found = true
	}
	return found, nil
}

// InputsHash returns the hash a project image is built from: its Containerfile
// and build context, and the org's base when the Containerfile starts from it.
// An image whose recorded hash differs was built from other files.
func InputsHash(ctx context.Context, c config.Config, home state.Home) (string, error) {
	hash, err := Hash(ctx, filepath.Dir(c.Project.Containerfile))
	if err != nil {
		return "", err
	}
	if hash, err = withTools(hash, c); err != nil {
		return "", err
	}
	fromBase, err := StartsFromBase(c.Project.Containerfile)
	if err != nil || !fromBase {
		return hash, err
	}
	base, err := orgBaseSource(ctx, home, c.Org)
	if err != nil {
		return "", err
	}
	defer base.cleanup()
	return withBase(hash, base.version), nil
}

// withTools adds the configured tools to the hash of a Containerfile that
// declares their build argument, so that a changed tool or option changes
// the hash as a changed Containerfile does; a Containerfile that does not declare
// it gets no tools from the configuration.
func withTools(hash string, c config.Config) (string, error) {
	arg, err := toolsArg(c)
	if err != nil || arg == "" {
		return hash, err
	}
	sum := sha256.Sum256([]byte(hash + " tools " + arg))
	return hex.EncodeToString(sum[:]), nil
}

// toolsArg returns the value of the tools' build argument for the project's
// Containerfile: the configured tools with their options, as YAML, when the
// Containerfile declares the argument, or "" when it does not.
func toolsArg(c config.Config) (string, error) {
	data, err := os.ReadFile(c.Project.Containerfile)
	if err != nil {
		return "", err
	}
	if !declaresArg(data, protocol.ToolsArg) {
		return "", nil
	}
	return tools.Document(c.Tools), nil
}

// declaresArg reports whether a Containerfile declares a build argument with an
// ARG instruction, with or without a default.
func declaresArg(containerfile []byte, name string) bool {
	for _, line := range strings.Split(string(containerfile), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "ARG") {
			if declared, _, _ := strings.Cut(fields[1], "="); declared == name {
				return true
			}
		}
	}
	return false
}

// withBase combines a build context's hash with the base's version.
func withBase(hash, baseVersion string) string {
	sum := sha256.Sum256([]byte(hash + " " + baseVersion))
	return hex.EncodeToString(sum[:])
}

// withGeneratedLine puts "# <generated>" at the top of a file, after the
// first line when it is a script's #! line.
func withGeneratedLine(data []byte, generated string) []byte {
	line := []byte("# " + generated + "\n#\n")
	if bytes.HasPrefix(data, []byte("#!")) {
		first, rest, _ := bytes.Cut(data, []byte("\n"))
		return slices.Concat(first, []byte("\n"), line, rest)
	}
	return slices.Concat(line, data)
}
