//go:build !indicis_backend

package store

import "errors"

const hasIndicis = false

var errIndicisDisabled = errors.New("AIDE was built without indicis_backend")

func openPacked(CodeLocation) (*CodeStore, error) { return nil, errIndicisDisabled }
func openExternal(string) (externalSearch, error) { return nil, errIndicisDisabled }
