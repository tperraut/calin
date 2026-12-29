//go:build !linux

package process

func awaitExit(int) {}
