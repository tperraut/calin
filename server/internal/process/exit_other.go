//go:build !linux && !darwin

package process

func awaitExit(int) {}
