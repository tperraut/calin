package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"syscall"

	"calin/internal/core/repos"
)

func initHome(ctx context.Context, inv invocation, defaults instance, stdout io.Writer) error {
	dir := "."
	if value, ok := inv.lookup("DIR"); ok {
		dir = value
	}
	dir, err := absolute(dir)
	if err != nil {
		return err
	}
	var scan []string
	for _, value := range inv.values["scan"] {
		path, err := absolute(value)
		if err != nil {
			return err
		}
		scan = append(scan, path)
	}
	report, err := repos.Init(ctx, dir, scan)
	if err != nil {
		return err
	}
	_, _ = io.WriteString(stdout, repos.Summary(report, "http://"+defaults.bind))
	return nil
}

// absolute takes path from the current folder, keeping ".." for the kernel to read.
func absolute(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	here, err := syscall.Getwd()
	if err != nil {
		return "", caused{"cannot read the current directory", err}
	}
	if path == "." {
		return here, nil
	}
	return strings.TrimSuffix(here, "/") + "/" + path, nil
}
