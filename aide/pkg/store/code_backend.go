package store

import "github.com/jmylchreest/aide/aide/pkg/code"

// Only the optional build links the native SDK. The checkout owner selects
// the backend once, before any files are opened.
type externalSearch interface {
	check(*CodeStore) error
	finishPublication(*CodeStore) error
	indexBatch([]string, []*code.Symbol) error
	search(*CodeStore, string, code.SearchOptions) ([]*CodeSearchResult, error)
	beginChanges(*CodeStore) (func() error, error)
	clear() error
	close() error
}

// The packed primary is only used for rebuildable code data. Reads run
// under viewMu and mutations publish a matched search reader and catalog.
type packedIndex interface {
	getSymbol(string) (*code.Symbol, error)
	getReference(string) (*code.Reference, error)
	searchReferences(code.ReferenceSearchOptions) ([]*code.Reference, error)
	fileReferenceCandidates(string, []string) ([]*code.Reference, error)
	getFileInfo(string) (*code.FileInfo, error)
	listAllFileInfo() ([]*code.FileInfo, error)
	getFileSymbols(string) ([]*code.Symbol, error)
	topReferencedSymbols(int, string) ([]*code.SymbolRefCount, error)
	listAllSymbols(int) ([]*code.Symbol, error)
	listAllReferences(int) ([]*code.Reference, error)
	seedFile(string, string, string) (code.FileBatch, error)
	paths() []string
	stats() (*code.IndexStats, error)
	visitDefinitions(func(string, string)) error
	moduleReferences(string) ([]ModuleReference, error)
	addSymbol(*code.Symbol) error
	deleteSymbol(string) error
	addReference(*code.Reference) error
	clearFileReferences(string) error
	clearFile(string) error
	setFileInfo(*code.FileInfo) error
	indexFiles([]code.FileBatch) error
	clear() error
	close() error
}

func (s *CodeStore) PackedCode() bool { return s.packed != nil }

// BeginChanges is called under LockIndex. Bolt/Bleve already publishes
// at the end of each bounded batch.
func (s *CodeStore) BeginChanges() (func() error, error) {
	if s.ext == nil {
		return func() error { return nil }, nil
	}
	return s.ext.beginChanges(s)
}
