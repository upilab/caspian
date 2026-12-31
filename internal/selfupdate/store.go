// The component store under ~/.caspian/components.
//
// It checks the components a manifest names and installs the missing or modified ones from a
// release.
//
// Key responsibilities:
//
//   - Check: the status of each component of a manifest ([Check]).
//   - Install: downloads a component, decompresses it if needed, checks its checksum and only then
//     moves it into the store ([Ensure]); a disk image keeps its blocks of zeros as holes.

package selfupdate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"caspian/internal/state"
)

// Status says whether a component is ready to use.
type Status int

// The states of a component in the store.
const (
	Present  Status = iota // stored, with the right checksum
	Missing                // not stored yet
	Modified               // stored, but its checksum does not match
)

// Check returns the status of each component of a manifest, in its order.
func Check(home state.Home, m Manifest) ([]Status, error) {
	out := make([]Status, 0, len(m.Components))
	for _, c := range m.Components {
		sum, err := fileSHA256(home.Component(c.Name, c.Version, c.File))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			out = append(out, Missing)
		case err != nil:
			return nil, err
		case sum == c.SHA256:
			out = append(out, Present)
		default:
			out = append(out, Modified)
		}
	}
	return out, nil
}

// Path returns where a component is stored.
func Path(home state.Home, c Component) string {
	return home.Component(c.Name, c.Version, c.File)
}

// Ensure downloads every component of a manifest that is missing or
// modified. progress receives one line per download.
func Ensure(ctx context.Context, home state.Home, src *Source, m Manifest, progress io.Writer) error {
	statuses, err := Check(home, m)
	if err != nil {
		return err
	}
	for i, c := range m.Components {
		if statuses[i] == Present {
			continue
		}
		if err := install(ctx, home, src, c, progress); err != nil {
			return fmt.Errorf("component %s %s: %w", c.Name, c.Version, err)
		}
	}
	return nil
}

// install downloads one component, decompresses it if needed, checks its
// checksum and only then moves it into the store.
func install(ctx context.Context, home state.Home, src *Source, c Component, progress io.Writer) error {
	target := Path(home, c)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	name := c.Download
	if name == "" {
		name = c.File
	}
	_, _ = fmt.Fprintf(progress, "downloading %s %s (%s)\n", c.Name, c.Version, name)
	body, err := src.openComponent(ctx, c, name)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	var reader io.Reader = body
	// Only a compressed copy (Download, File + ".gz") is decompressed; a file
	// stored compressed, such as initramfs.cpio.gz, is kept as it is.
	if c.Download != "" && c.Download != c.File && strings.HasSuffix(name, ".gz") {
		gz, err := gzip.NewReader(body)
		if err != nil {
			return err
		}
		defer func() { _ = gz.Close() }()
		reader = gz
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".download-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	sum, err := writeSparse(tmp, reader)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if sum != c.SHA256 {
		return fmt.Errorf("checksum mismatch: got %s, the manifest says %s", sum, c.SHA256)
	}
	mode := os.FileMode(0o644)
	if c.Name == "cloud-hypervisor" {
		mode = 0o755
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// sparseBlock is the size of the blocks writeSparse checks for zeros.
const sparseBlock = 64 * 1024

// writeSparse copies r to f, leaving blocks of zeros as holes so a disk image
// such as the builder disk takes only the space its data needs, and returns
// the SHA-256 of everything copied.
func writeSparse(f *os.File, r io.Reader) (string, error) {
	hash := sha256.New()
	buf := make([]byte, sparseBlock)
	zeros := make([]byte, sparseBlock)
	var size int64
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			hash.Write(buf[:n])
			if bytes.Equal(buf[:n], zeros[:n]) {
				if _, err := f.Seek(int64(n), io.SeekCurrent); err != nil {
					return "", err
				}
			} else if _, err := f.Write(buf[:n]); err != nil {
				return "", err
			}
			size += int64(n)
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			break
		}
		if err != nil {
			return "", err
		}
	}
	// A file that ends in a hole needs its length set explicitly.
	if err := f.Truncate(size); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// fileSHA256 returns the SHA-256 of a file.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
