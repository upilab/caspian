// Command mkinitramfs writes Caspian's initramfs, a gzip-compressed cpio archive.
//
// The archive (newc format) holds caspian-init as /init, a static mke2fs, the folders the boot
// sequence mounts on, /dev/console, and /opt/caspian: Caspian's programs and files for the VM
// and its builds, which the guest mounts there. It is written directly, so it needs no root to give
// the entries owner 0:0 or to create the device node.
//
// Key responsibilities:
//
//   - Entries: the files, folders and device node of the archive, with the two binaries read
//     from the given paths, and the files of /opt/caspian from a folder.
//   - Documentation: the pages for users in /opt/caspian/share, for the agents in the VM. The
//     pictures stay out, since every VM would keep them in memory; the pages say the same in text.
//   - Format: each newc header, name and data, padded to a multiple of four bytes, then the
//     trailer.
//   - Reproducibility: every entry is owned by root, with a zero modification time and a
//     sequential inode number, so the same inputs always give the same bytes.
//
// Usage: mkinitramfs -init <caspian-init> -mke2fs <mke2fs> [-opt <folder>] -o <initramfs.cpio.gz>
package main

import (
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"caspian"
)

// entry is one file, folder or device node of the archive.
type entry struct {
	name     string // path without the leading slash
	mode     uint32 // type and permission bits, as in st_mode
	data     []byte // file contents
	devMajor uint32 // for device nodes
	devMinor uint32 // for device nodes
}

// File type bits of st_mode.
const (
	typeDir  = 0o040000
	typeFile = 0o100000
	typeChar = 0o020000
)

func main() {
	initBinary := flag.String("init", "", "path of the static caspian-init binary")
	mke2fs := flag.String("mke2fs", "", "path of the static mke2fs binary")
	opt := flag.String("opt", "", "folder whose files go to /opt/caspian")
	output := flag.String("o", "", "path of the initramfs to write")
	flag.Parse()
	if *initBinary == "" || *mke2fs == "" || *output == "" {
		flag.Usage()
		os.Exit(2)
	}
	if err := build(*initBinary, *mke2fs, *opt, *output); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "mkinitramfs:", err)
		os.Exit(1)
	}
}

// build reads the two binaries and the files of opt, when given, and writes
// the compressed archive to output.
func build(initBinary, mke2fs, opt, output string) error {
	initData, err := os.ReadFile(initBinary)
	if err != nil {
		return err
	}
	mke2fsData, err := os.ReadFile(mke2fs)
	if err != nil {
		return err
	}
	entries := []entry{
		{name: "dev", mode: typeDir | 0o755},
		{name: "dev/console", mode: typeChar | 0o600, devMajor: 5, devMinor: 1},
		{name: "init", mode: typeFile | 0o755, data: initData},
		{name: "mnt", mode: typeDir | 0o755},
		{name: "proc", mode: typeDir | 0o755},
		{name: "run", mode: typeDir | 0o755},
		{name: "sbin", mode: typeDir | 0o755},
		{name: "sbin/mke2fs", mode: typeFile | 0o755, data: mke2fsData},
		{name: "sys", mode: typeDir | 0o755},
	}
	if opt != "" {
		release, err := folderEntries(opt, "opt/caspian")
		if err != nil {
			return err
		}
		pages, err := pageEntries("opt/caspian/share")
		if err != nil {
			return err
		}
		entries = append(append(entries, release...), pages...)
	}
	f, err := os.Create(output)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(f)
	if err := writeArchive(zw, entries); err != nil {
		_ = f.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// folderEntries returns the entries of the folders of prefix and of
// everything under dir, which goes under prefix, in name order. A file keeps
// only whether it is executable; anything other than files and folders is
// refused.
func folderEntries(dir, prefix string) ([]entry, error) {
	entries := []entry{
		{name: filepath.Dir(prefix), mode: typeDir | 0o755},
		{name: prefix, mode: typeDir | 0o755},
	}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return err
		}
		name := prefix + "/" + filepath.ToSlash(rel)
		switch {
		case d.IsDir():
			entries = append(entries, entry{name: name, mode: typeDir | 0o755})
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			mode := uint32(0o644)
			if info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			entries = append(entries, entry{name: name, mode: typeFile | mode, data: data})
		default:
			return fmt.Errorf("%s: only files and folders go into the initramfs", path)
		}
		return nil
	})
	return entries, err
}

// pageEntries returns the entries of the documentation in prefix: its pages and the license, without
// the pictures.
func pageEntries(prefix string) ([]entry, error) {
	var entries []entry
	err := fs.WalkDir(caspian.Documentation, ".", func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case path == caspian.Pictures:
			return fs.SkipDir
		case d.IsDir():
			entries = append(entries, entry{name: filepath.Join(prefix, path), mode: typeDir | 0o755})
			return nil
		}
		data, err := caspian.Documentation.ReadFile(path)
		entries = append(entries, entry{name: filepath.Join(prefix, path), mode: typeFile | 0o644, data: data})
		return err
	})
	return entries, err
}

// writeArchive writes entries and the trailer as a newc cpio archive. Every
// entry is owned by root, has a zero modification time and a sequential inode
// number, so the archive is reproducible.
func writeArchive(w io.Writer, entries []entry) error {
	for i, e := range entries {
		if err := writeEntry(w, uint32(i+1), e); err != nil {
			return err
		}
	}
	return writeEntry(w, 0, entry{name: "TRAILER!!!"})
}

// writeEntry writes one newc header, the name and the data, each padded to a
// multiple of four bytes as the format requires. The kernel documents the
// format as it reads it, in "initramfs buffer format":
// https://docs.kernel.org/driver-api/early-userspace/buffer-format.html
// (Documentation/driver-api/early-userspace/buffer-format.rst in its source).
func writeEntry(w io.Writer, inode uint32, e entry) error {
	// The header's fields in their order, named as in that document. After
	// the magic, each is eight hexadecimal digits.
	const magic = "070701" // c_magic: the newc format; "070702" is the same with a checksum
	var (
		ino       = inode           // c_ino: a number of the entry's own
		mode      = e.mode          // c_mode: the type and permissions, as st_mode in stat(2)
		uid       = 0               // c_uid: every entry is root's
		gid       = 0               // c_gid: root's group
		nlink     = 1               // c_nlink: no hard links
		mtime     = 0               // c_mtime: one fixed time, so the same inputs give the same archive
		fileSize  = len(e.data)     // c_filesize: zero for folders and device nodes
		devMajor  = 0               // c_maj: the major number of the device the file is on, used only for hard links
		devMinor  = 0               // c_min: its minor number
		rdevMajor = e.devMajor      // c_rmaj: the major number of the device that a device node stands for
		rdevMinor = e.devMinor      // c_rmin: its minor number
		nameSize  = len(e.name) + 1 // c_namesize: with the terminating NUL
		checksum  = 0               // c_chksum: zero, since the magic says there is none
	)
	header := fmt.Sprintf("%s%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X%08X", magic,
		ino, mode, uid, gid, nlink, mtime, fileSize, devMajor, devMinor, rdevMajor, rdevMinor, nameSize, checksum)
	if _, err := io.WriteString(w, header+e.name+"\x00"); err != nil {
		return err
	}
	if err := pad(w, len(header)+nameSize); err != nil {
		return err
	}
	if _, err := w.Write(e.data); err != nil {
		return err
	}
	return pad(w, len(e.data))
}

// pad writes the zero bytes that bring a section of length n to a multiple of
// four.
func pad(w io.Writer, n int) error {
	if r := n % 4; r != 0 {
		_, err := w.Write(make([]byte, 4-r))
		return err
	}
	return nil
}
