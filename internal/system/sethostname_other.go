//go:build !linux

package system

func sethostname(string) error { return nil }
