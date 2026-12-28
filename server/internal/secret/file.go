package secret

import (
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
)

func createTemporary(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}

func writeAndSync(f interface {
	io.Writer
	Sync() error
}, data []byte) error {
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

func WriteTemporary(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := syscall.Unlink(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := createTemporary(tmp)
	if err != nil {
		return err
	}
	err = writeAndSync(f, data)
	_ = f.Close()
	if err != nil {
		_ = syscall.Unlink(tmp)
	}
	return err
}

func WriteAtomically(path string, data []byte) error {
	if err := WriteTemporary(path, data); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		_ = syscall.Unlink(path + ".tmp")
		return err
	}
	syncParent(path)
	return nil
}
func syncParent(path string) {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		if d, err := os.Open(path[:i+1]); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
}
func CreateAtomically(path string, data []byte) (bool, error) {
	if err := WriteTemporary(path, data); err != nil {
		return false, err
	}
	err := os.Link(path+".tmp", path)
	_ = syscall.Unlink(path + ".tmp")
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	syncParent(path)
	return true, nil
}
func Tighten(path string) (bool, error) {
	m, err := os.Stat(path)
	if err != nil || m.Mode().Perm()&077 == 0 {
		return false, err
	}
	err = os.Chmod(path, 0600)
	return err == nil, err
}
