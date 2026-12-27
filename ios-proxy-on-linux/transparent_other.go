//go:build !linux

package main

import (
	"errors"

	"rhodes.local/iosproxy"
)

func runTransparent(server *iosproxy.Server, opts transparentOptions) error {
	return errors.New("transparent mode is only supported on Linux")
}

func cleanupTransparent(opts transparentOptions) error {
	return errors.New("transparent cleanup is only supported on Linux")
}
