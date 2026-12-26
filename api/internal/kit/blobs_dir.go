package kit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DirBlobs is Blobs in a folder, for tests and local runs: an object is a
// file under the folder, at its name, its content type in a hidden file
// beside it. Every access goes through an os.Root of the folder, so no name,
// and no link in the folder, reaches outside it.
type DirBlobs struct {
	dir string
}

// NewDirBlobs is the folder dir as Blobs; it is made as the first object is.
func NewDirBlobs(dir string) *DirBlobs { return &DirBlobs{dir: dir} }

// dirBlobName is name as a path under the folder, refused where it is not a
// plain relative path of plain elements: no "..", no element that starts
// with a dot (the hidden files the folder keeps beside each object), nothing
// absolute, no backslash.
func dirBlobName(name string) (string, error) {
	if name == "" || strings.ContainsAny(name, "\\\x00") || path.Clean(name) != name || path.IsAbs(name) {
		return "", fmt.Errorf("kit: %q is not an object's name", name)
	}
	for _, el := range strings.Split(name, "/") {
		if el == "" || strings.HasPrefix(el, ".") {
			return "", fmt.Errorf("kit: %q is not an object's name", name)
		}
	}
	p := filepath.FromSlash(name)
	if !filepath.IsLocal(p) {
		return "", fmt.Errorf("kit: %q is not an object's name", name)
	}
	return p, nil
}

// typeFile is the hidden file beside p holding its content type.
func typeFile(p string) string {
	return filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".content-type")
}

func (d *DirBlobs) root() (*os.Root, error) {
	if err := os.MkdirAll(d.dir, 0o755); err != nil {
		return nil, err
	}
	return os.OpenRoot(d.dir)
}

func (d *DirBlobs) Put(_ context.Context, name, contentType string, body io.Reader, size int64) error {
	p, err := dirBlobName(name)
	if err != nil {
		return err
	}
	root, err := d.root()
	if err != nil {
		return err
	}
	defer root.Close()
	if dir := filepath.Dir(p); dir != "." {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	nonce, err := mediaRandom(8)
	if err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(p), "."+filepath.Base(p)+".put-"+nonce)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && size >= 0 && n != size {
		err = fmt.Errorf("kit: %s was %d bytes, not the %d said", name, n, size)
	}
	if err == nil {
		err = root.WriteFile(typeFile(p), []byte(contentType), 0o644)
	}
	if err == nil {
		err = root.Rename(tmp, p)
	}
	if err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func (d *DirBlobs) Get(_ context.Context, name string) (io.ReadCloser, string, int64, error) {
	p, err := dirBlobName(name)
	if err != nil {
		return nil, "", 0, ErrBlobNotFound
	}
	root, err := os.OpenRoot(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", 0, ErrBlobNotFound
	}
	if err != nil {
		return nil, "", 0, err
	}
	defer root.Close()
	f, err := root.Open(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", 0, ErrBlobNotFound
	}
	if err != nil {
		return nil, "", 0, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = ErrBlobNotFound
		}
		return nil, "", 0, err
	}
	contentType := "application/octet-stream"
	if b, err := root.ReadFile(typeFile(p)); err == nil {
		contentType = string(b)
	}
	return f, contentType, info.Size(), nil
}

func (d *DirBlobs) GetFrom(ctx context.Context, name string, offset int64) (io.ReadCloser, error) {
	body, _, _, err := d.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	if _, err := body.(io.Seeker).Seek(offset, io.SeekStart); err != nil {
		body.Close()
		return nil, err
	}
	return body, nil
}

func (d *DirBlobs) Delete(_ context.Context, name string) error {
	p, err := dirBlobName(name)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(d.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range []string{p, typeFile(p)} {
		if err := root.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
