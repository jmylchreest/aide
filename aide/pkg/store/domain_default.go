//go:build !indicis_backend

package store

func openIndicisDomain(dir, domain string) (domainIndex, error) { return nil, errIndicisDisabled }
