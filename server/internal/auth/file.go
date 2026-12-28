package auth

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"unicode"
)

type LoadedFile string

const (
	Missing LoadedFile = "missing"
	Loaded  LoadedFile = "loaded"
	Corrupt LoadedFile = "corrupt"
)

func cleanText(text string) string {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
			n++
			if n == 200 {
				break
			}
		}
	}
	return b.String()
}

func writeTemporary(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := syscall.Unlink(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	_ = f.Close()
	if err != nil {
		_ = syscall.Unlink(tmp)
	}
	return err
}

func writeAtomically(path string, data []byte) error {
	if err := writeTemporary(path, data); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		_ = syscall.Unlink(path + ".tmp")
		return err
	}
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		if d, err := os.Open(path[:i+1]); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}
