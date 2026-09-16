package objectstore

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type FS struct {
	Root string
}

func NewFS(root string) *FS {
	if strings.TrimSpace(root) == "" {
		root = "data/objects"
	}
	return &FS{Root: root}
}

func (f *FS) abs(key string) (string, error) {
	if strings.Contains(key, "..") || strings.HasPrefix(key, "/") || strings.Contains(key, `\`) {
		return "", ErrDenied
	}
	return filepath.Join(f.Root, filepath.FromSlash(key)), nil
}

func (f *FS) Put(_ context.Context, key string, r io.Reader, _ int64, _ string) error {
	path, err := f.abs(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, r)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, path)
}

func (f *FS) Get(_ context.Context, key string) (io.ReadCloser, Object, error) {
	path, err := f.abs(key)
	if err != nil {
		return nil, Object{}, err
	}
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, Object{}, ErrNotFound
		}
		return nil, Object{}, err
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, Object{}, err
	}
	return fh, Object{Key: key, Size: st.Size(), ContentType: "application/octet-stream"}, nil
}

func (f *FS) Delete(_ context.Context, key string) error {
	path, err := f.abs(key)
	if err != nil {
		return err
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
