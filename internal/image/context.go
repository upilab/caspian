// The build context: the folder that holds the Containerfile.
//
// The context is sent to the builder VM as a tar stream, and its hash is recorded with the image,
// so a changed Containerfile can be noticed. No mount may share the folder, so it never holds what a
// VM wrote.
//
// Key responsibilities:
//
//   - Contents: its folders and regular files, sorted by path, without .git, links or special
//     files; reading stops at Ctrl-C, since a big folder takes long.
//   - Hash: each file's path, mode and content, not times, so a fresh checkout of the same files
//     has the same hash ([Hash]).
//   - Tar: the stream the builder receives ([WriteTar]).

package image

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// excluded are never part of a build context: Git's history is large and
// never needed by a Containerfile.
var excluded = []string{".git"}

// entry is one file or folder of a build context.
type entry struct {
	rel  string // the path relative to the context, with "/"
	path string // the path on disk
	info fs.FileInfo
}

// walk lists the folders and regular files of a context, sorted by path.
// Links and other special files are left out. It stops when ctx ends
// (Ctrl-C), since a big folder takes long to read.
func walk(ctx context.Context, dir string) ([]entry, error) {
	// A context reached through a symbolic link is the folder it names; the
	// links inside it are still left out.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	var entries []entry
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		if slices.Contains(excluded, d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() || info.Mode().IsRegular() {
			entries = append(entries, entry{rel: filepath.ToSlash(rel), path: path, info: info})
		}
		return nil
	})
	return entries, err
}

// Hash returns the SHA-256 of a build context.
func Hash(ctx context.Context, dir string) (string, error) {
	entries, err := walk(ctx, dir)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(hash, "%s\x00%o\x00", e.rel, e.info.Mode())
		if e.info.Mode().IsRegular() {
			if err := copyFile(hash, e.path); err != nil {
				return "", err
			}
		}
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// WriteTar writes a build context as a tar stream.
func WriteTar(ctx context.Context, w io.Writer, dir string) error {
	entries, err := walk(ctx, dir)
	if err != nil {
		return err
	}
	archive := tar.NewWriter(w)
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(e.info, "")
		if err != nil {
			return err
		}
		header.Name = e.rel
		header.Uid, header.Gid, header.Uname, header.Gname = 0, 0, "", ""
		if err := archive.WriteHeader(header); err != nil {
			return err
		}
		if e.info.Mode().IsRegular() {
			if err := copyFile(archive, e.path); err != nil {
				return err
			}
		}
	}
	return archive.Close()
}

// copyFile copies a file's content to w.
func copyFile(w io.Writer, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.Copy(w, f)
	return err
}
