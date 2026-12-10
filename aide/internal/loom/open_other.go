//go:build !unix

package loom

import "os"

func openSource(path string) (*os.File, error) { return os.Open(path) }
