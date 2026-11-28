package reference

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// An app's code the customer uploads as a .zip, for those who would rather
// not connect GitHub: read in memory into the same digest a repository is,
// and kept nowhere. Only the files the digest reads are decompressed, each
// within the limits, so a zip that would expand to more than RAK reads is
// never expanded.

// MaxUploadBytes is the largest .zip RAK reads.
const MaxUploadBytes = 20 << 20

// MaxUploadFiles is the most entries a .zip's listing is read for: past it
// the listing is cut, as GitHub cuts a large tree.
const MaxUploadFiles = 20000

var (
	// ErrUploadNotZip is an upload that is not a .zip archive/zip reads: not
	// a zip, damaged, or cut short.
	ErrUploadNotZip = errors.New("reference: the upload is not a .zip RAK can read")
	// ErrUploadTooLarge is an upload larger than MaxUploadBytes.
	ErrUploadTooLarge = errors.New("reference: the upload is larger than RAK reads")
	// ErrUploadEmpty is a .zip with no file RAK may read: empty, or holding
	// only folders, links and encrypted files.
	ErrUploadEmpty = errors.New("reference: the upload has no files")
)

// ReadZip reads an uploaded .zip of an app's code, named name as the
// customer's computer named it, into a Snapshot and its digest, within lim:
// the same choice of files a repository's read makes, from the zip's own
// listing. Its Repo is the app's name, from the file's name or the zip's one
// top folder; its Commit the SHA-256 of the zip, so the same upload reads
// alike; it has no address, branch or licence.
//
// Folders, links, encrypted files, a path that would reach outside the zip
// (an absolute one, or one with ..), and macOS's __MACOSX copies are left
// out of the listing; they are never read.
func ReadZip(data []byte, name string, lim Limits) (Snapshot, error) {
	if len(data) > MaxUploadBytes {
		return Snapshot{}, ErrUploadTooLarge
	}
	lim = (&Reader{Limits: lim}).limits()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Snapshot{}, ErrUploadNotZip
	}

	files := map[string]*zip.File{}
	var paths []string
	cut := false
	for _, f := range zr.File {
		p, ok := zipPath(f)
		if !ok {
			continue
		}
		if _, dup := files[p]; dup {
			continue
		}
		if len(paths) >= MaxUploadFiles {
			cut = true
			break
		}
		files[p] = f
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return Snapshot{}, ErrUploadEmpty
	}

	// GitHub's Download ZIP, and most zips of a folder, put every file in
	// one top folder: the app's files are what is in it.
	top := oneTopFolder(paths)
	blobs := make([]treeEntry, 0, len(paths))
	byPath := make(map[string]*zip.File, len(paths))
	for _, p := range paths {
		f := files[p]
		if top != "" {
			p = strings.TrimPrefix(p, top+"/")
		}
		byPath[p] = f
		blobs = append(blobs, treeEntry{Path: p, Type: "blob", Size: sizeOf(f)})
	}

	sum := sha256.Sum256(data)
	snap := Snapshot{
		Source: SourceUpload, Repo: uploadName(name, top), UploadName: cleanFileName(name),
		Commit: hex.EncodeToString(sum[:]), Files: len(blobs), TreeCut: cut,
	}
	plan := choose(blobs, lim)
	contents := readZipFiles(byPath, plan.read, lim)
	snap.Digest, snap.DigestCut = compose(snap, plan, contents, lim.Digest)
	return snap, nil
}

// zipPath is the path an entry's file is at, slashes forward, or false for
// one never listed: a folder, a link or anything but a file, an encrypted
// file, a path outside the zip or that no file system holds, and macOS's
// resource copies.
func zipPath(f *zip.File) (string, bool) {
	if f.Mode().IsDir() || !f.Mode().IsRegular() || f.Flags&0x1 != 0 {
		return "", false
	}
	p := strings.ReplaceAll(f.Name, `\`, "/")
	if strings.HasPrefix(p, "/") || strings.ContainsRune(p, 0) || !utf8.ValidString(p) || !fs.ValidPath(p) {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "__MACOSX" {
			return "", false
		}
	}
	return p, true
}

// oneTopFolder is the folder every path is in, "" where they are not all in
// one (or a file is at the top).
func oneTopFolder(paths []string) string {
	top := ""
	for _, p := range paths {
		first, _, nested := strings.Cut(p, "/")
		if !nested {
			return ""
		}
		if top == "" {
			top = first
		} else if first != top {
			return ""
		}
	}
	return top
}

// sizeOf is the size a file says it is, for choosing what to read: larger
// than an int holds reads as too large.
func sizeOf(f *zip.File) int {
	const most = 1 << 30
	if f.UncompressedSize64 > most {
		return most
	}
	return int(f.UncompressedSize64)
}

// readZipFiles is the text of the files chosen, each at most lim.FileBytes
// decompressed (a file that says it is smaller and is not is left out), all
// of them at most lim.ReadBytes; a file that does not open, is damaged, or
// is not text is left out.
func readZipFiles(files map[string]*zip.File, paths []string, lim Limits) map[string]string {
	out := map[string]string{}
	total := 0
	for _, p := range paths {
		f, ok := files[p]
		if !ok || sizeOf(f) > lim.FileBytes {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(rc, int64(lim.FileBytes)+1))
		rc.Close()
		if err != nil || len(body) > lim.FileBytes || bytes.IndexByte(body, 0) >= 0 || !utf8.Valid(body) {
			continue
		}
		if total+len(body) > lim.ReadBytes {
			continue
		}
		total += len(body)
		out[p] = string(body)
	}
	return out
}

// uploadName is the app's name for an upload: its file's name without .zip,
// or its one top folder where the file's name says nothing (GitHub's
// Download ZIP names a repository's shop-main.zip and its folder shop-main),
// else "the uploaded app".
func uploadName(fileName, top string) string {
	if n := appName(strings.TrimSuffix(strings.TrimSuffix(cleanFileName(fileName), ".zip"), ".ZIP")); n != "" {
		return n
	}
	if n := appName(top); n != "" {
		return n
	}
	return "the uploaded app"
}

// cleanFileName is an upload's own name as a line may hold it: its last part
// (a browser may send a path), at most 120 characters, no control
// characters; "" for none.
func cleanFileName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	name = path.Base(strings.TrimSpace(name))
	if name == "." || name == "/" {
		return ""
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(name) > 120 {
		name = string([]rune(name)[:120])
	}
	return strings.TrimSpace(name)
}

// appName is a name as a heading holds it: letters, digits, spaces and
// ._- kept, at most 100 characters; "" for none.
func appName(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '.', r == '_', r == '-':
			return r
		case r == ' ':
			return ' '
		}
		return -1
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > 100 {
		s = strings.TrimSpace(string([]rune(s)[:100]))
	}
	if strings.Trim(s, ".") == "" {
		return ""
	}
	return s
}
