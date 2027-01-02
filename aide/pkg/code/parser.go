// Package code provides code indexing and symbol extraction.
package code

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/grammar"
	"github.com/oklog/ulid/v2"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
)

// Parser extracts symbols from source code using tree-sitter queries.
// Languages are loaded via the grammar.Loader (built-in or dynamic).
// Queries are compiled and cached lazily per language.
type Parser struct {
	mu         sync.Mutex
	loader     grammar.Loader
	registry   *grammar.PackRegistry            // Grammar pack metadata
	languages  map[string]*tree_sitter.Language // Loaded grammars (cache)
	queries    map[string]*tree_sitter.Query    // Compiled tag queries (cache)
	refQueries map[string]*tree_sitter.Query    // Compiled reference queries (cache)
}

// Close releases all cached tree-sitter queries. The Parser must not be used
// after Close is called. Languages are owned by the loader and are not freed.
func (p *Parser) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for lang, q := range p.queries {
		q.Close()
		delete(p.queries, lang)
	}
	for lang, q := range p.refQueries {
		q.Close()
		delete(p.refQueries, lang)
	}
}

// NewParser creates a new code parser backed by the given grammar loader.
// Uses the default PackRegistry for query/metadata lookups.
// Grammars and queries are loaded lazily on first use.
func NewParser(loader grammar.Loader) *Parser {
	return NewParserWithRegistry(loader, nil)
}

// NewParserWithRegistry creates a parser with an explicit PackRegistry.
// If registry is nil, the DefaultPackRegistry is used.
func NewParserWithRegistry(loader grammar.Loader, registry *grammar.PackRegistry) *Parser {
	if registry == nil {
		registry = grammar.DefaultPackRegistry()
	}
	return &Parser{
		loader:     loader,
		registry:   registry,
		languages:  make(map[string]*tree_sitter.Language),
		queries:    make(map[string]*tree_sitter.Query),
		refQueries: make(map[string]*tree_sitter.Query),
	}
}

// getLanguage returns the tree-sitter language for a given language name,
// loading and caching it on first access.
func (p *Parser) getLanguage(lang string) *tree_sitter.Language {
	p.mu.Lock()
	defer p.mu.Unlock()

	if l, ok := p.languages[lang]; ok {
		return l
	}

	l, err := p.loader.Load(context.Background(), lang)
	if err != nil {
		return nil
	}

	p.languages[lang] = l
	return l
}

// getQuery returns a compiled query for a language from the given cache,
// compiling and caching it on first access. Also loads the grammar if needed.
func (p *Parser) getQuery(lang string, cache map[string]*tree_sitter.Query, patternFn func(*grammar.Pack) string) *tree_sitter.Query {
	p.mu.Lock()
	defer p.mu.Unlock()

	if q, ok := cache[lang]; ok {
		return q
	}

	// Look up query from pack registry.
	pack := p.registry.Get(lang)
	if pack == nil {
		return nil
	}
	pattern := patternFn(pack)
	if pattern == "" {
		return nil
	}

	// Ensure language grammar is loaded
	sitterLang, ok := p.languages[lang]
	if !ok {
		l, err := p.loader.Load(context.Background(), lang)
		if err != nil {
			return nil
		}
		sitterLang = l
		p.languages[lang] = sitterLang
	}

	q, qErr := tree_sitter.NewQuery(sitterLang, pattern)
	if qErr != nil {
		return nil
	}

	cache[lang] = q
	return q
}

// getTagQuery returns the compiled tag query for a language.
func (p *Parser) getTagQuery(lang string) *tree_sitter.Query {
	return p.getQuery(lang, p.queries, func(pack *grammar.Pack) string { return pack.Queries.Tags })
}

// getRefQuery returns the compiled reference query for a language.
func (p *Parser) getRefQuery(lang string) *tree_sitter.Query {
	return p.getQuery(lang, p.refQueries, func(pack *grammar.Pack) string { return pack.Queries.Refs })
}

// DetectLanguage determines the language for a file using multiple heuristics:
// 1. File extension (fastest, covers ~95% of cases)
// 2. Known filenames (Makefile, Jenkinsfile, etc.)
// 3. Shebang line (for extensionless scripts, requires content)
//
// Uses the default PackRegistry for lookups, with fallback to hardcoded maps.
func DetectLanguage(filePath string, content []byte) string {
	reg := grammar.DefaultPackRegistry()

	// 1. Try file extension
	ext := strings.ToLower(filepath.Ext(filePath))
	if lang, ok := reg.LangForExtension(ext); ok {
		return lang
	}

	// 2. Try known filenames
	base := filepath.Base(filePath)
	if lang, ok := reg.LangForFilename(base); ok {
		return lang
	}

	// 3. Try shebang (if content provided)
	if len(content) > 0 {
		return detectShebang(content)
	}

	return ""
}

// detectShebang parses the first line of content for a shebang interpreter.
// Uses the default PackRegistry for lookups.
func detectShebang(content []byte) string {
	scanner := bufio.NewScanner(bytes.NewReader(content))
	if !scanner.Scan() {
		return ""
	}
	line := scanner.Text()

	if !strings.HasPrefix(line, "#!") {
		return ""
	}

	// Parse "#!/usr/bin/env python3" or "#!/usr/bin/python3"
	shebang := strings.TrimPrefix(line, "#!")
	shebang = strings.TrimSpace(shebang)

	// Split on whitespace to get the command
	parts := strings.Fields(shebang)
	if len(parts) == 0 {
		return ""
	}

	// If using /usr/bin/env, the interpreter is the next argument
	interpreter := filepath.Base(parts[0])
	if interpreter == "env" && len(parts) > 1 {
		interpreter = filepath.Base(parts[1])
	}

	reg := grammar.DefaultPackRegistry()

	// Try exact match via pack registry.
	if lang, ok := reg.LangForShebang(interpreter); ok {
		return lang
	}

	// Try stripping trailing digits (python3 -> python)
	stripped := strings.TrimRight(interpreter, "0123456789.")
	if lang, ok := reg.LangForShebang(stripped); ok {
		return lang
	}

	return ""
}

// readAndDetectLang reads a file and detects its language.
// Returns the content, detected language, and any read error.
// Returns empty lang (not an error) for unsupported languages.
func readAndDetectLang(filePath string) ([]byte, string, error) {
	lang := DetectLanguage(filePath, nil)

	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, "", err
	}

	if lang == "" {
		lang = detectShebang(content)
	}

	return content, lang, nil
}

// ParseFile parses a file and extracts symbols.
func (p *Parser) ParseFile(filePath string) ([]*Symbol, error) {
	content, lang, err := readAndDetectLang(filePath)
	if err != nil {
		return nil, err
	}
	if lang == "" {
		return nil, nil
	}
	return p.ParseContent(content, lang, filePath)
}

// parseTree creates a tree-sitter parser, parses the content, and calls fn with the root node.
// Handles parser/tree lifecycle (defer Close). Returns nil, nil if grammar or tree unavailable.
func (p *Parser) parseTree(content []byte, lang string, fn func(*tree_sitter.Node) (interface{}, error)) (interface{}, error) {
	language := p.getLanguage(lang)
	if language == nil {
		return nil, nil
	}

	parser := tree_sitter.NewParser()
	defer parser.Close()
	if err := parser.SetLanguage(language); err != nil {
		return nil, fmt.Errorf("set language %q: %w", lang, err)
	}

	tree := parser.Parse(content, nil)
	if tree == nil {
		return nil, nil
	}
	defer tree.Close()

	return fn(tree.RootNode())
}

// ParseForIndex extracts definitions and references from the same syntax tree.
// Each query is optional because a grammar may supply only one of them.
func (p *Parser) ParseForIndex(content []byte, lang, filePath string) ([]*Symbol, []*Reference, error) {
	var symbols []*Symbol
	var refs []*Reference
	_, err := p.parseTree(content, lang, func(root *tree_sitter.Node) (interface{}, error) {
		if q := p.getTagQuery(lang); q != nil {
			symbols = p.extractWithQuery(q, root, content, filePath, lang)
		}
		if q := p.getRefQuery(lang); q != nil {
			refs = p.extractReferences(q, root, content, filePath, lang)
		}
		return nil, nil
	})
	return symbols, refs, err
}

// ParseContent parses source code and extracts symbols.
func (p *Parser) ParseContent(content []byte, lang, filePath string) ([]*Symbol, error) {
	result, err := p.parseTree(content, lang, func(root *tree_sitter.Node) (interface{}, error) {
		if query := p.getTagQuery(lang); query != nil {
			return p.extractWithQuery(query, root, content, filePath, lang), nil
		}
		return nil, nil
	})
	if result == nil {
		return nil, err
	}
	return result.([]*Symbol), err
}

// extractWithQuery extracts symbols using a tree-sitter query.
// This is the preferred method as it uses standard tags.scm patterns.
func (p *Parser) extractWithQuery(query *tree_sitter.Query, root *tree_sitter.Node, content []byte, filePath, lang string) []*Symbol {
	var symbols []*Symbol
	type definitionKey struct {
		start, end uint
		name, kind string
	}
	seen := make(map[definitionKey]bool)
	var definitionKeys []definitionKey
	specializedTypes := make(map[definitionKey]bool)

	cursor := tree_sitter.NewQueryCursor()
	defer cursor.Close()

	// Build capture name index
	captureNames := query.CaptureNames()
	nameIndex := -1
	defIndexes := make(map[uint32]string) // capture index -> kind (function, class, etc.)

	for i, captureName := range captureNames {
		if captureName == "name" {
			nameIndex = i
		} else if strings.HasPrefix(captureName, "definition.") {
			kind := strings.TrimPrefix(captureName, "definition.")
			defIndexes[uint32(i)] = kind
		}
	}

	matches := cursor.Matches(query, root, content)
	for match := matches.Next(); match != nil; match = matches.Next() {
		var name string
		var defNode *tree_sitter.Node
		var kind string

		for _, capture := range match.Captures {
			if int(capture.Index) == nameIndex {
				name = capture.Node.Utf8Text(content)
			}
			if k, ok := defIndexes[capture.Index]; ok {
				node := capture.Node
				defNode = &node
				kind = k
			}
		}

		if name == "" || defNode == nil {
			continue
		}

		// Dedupe by position
		key := definitionKey{defNode.StartByte(), defNode.EndByte(), name, kind}
		if seen[key] {
			continue
		}
		seen[key] = true
		if kind == "class" || kind == "interface" {
			sourceKey := key
			sourceKey.kind = ""
			specializedTypes[sourceKey] = true
		}

		// Map kind to our constants
		symbolKind := mapQueryKindToSymbolKind(kind)

		sym := &Symbol{
			ID:         ulid.Make().String(),
			Name:       name,
			Kind:       symbolKind,
			Signature:  p.extractSignature(defNode, content),
			DocComment: p.extractPrecedingComment(defNode, content),
			FilePath:   filePath,
			StartLine:  int(defNode.StartPosition().Row) + 1,
			EndLine:    int(defNode.EndPosition().Row) + 1,
			Language:   lang,
			CreatedAt:  time.Now(),
		}

		// Extract body range if present
		bodyNode := defNode.ChildByFieldName("body")
		if bodyNode != nil {
			sym.BodyStartLine = int(bodyNode.StartPosition().Row) + 1
			sym.BodyEndLine = int(bodyNode.EndPosition().Row) + 1
		}

		symbols = append(symbols, sym)
		definitionKeys = append(definitionKeys, key)
	}

	// Some tag queries capture a declaration both as a generic type and as a
	// class/interface. Prefer the specialized classification for that exact
	// syntax node, independent of query order. Byte ranges preserve distinct
	// declarations even when their names and line ranges happen to match.
	unique := symbols[:0]
	for i, sym := range symbols {
		key := definitionKeys[i]
		if key.kind == "type" {
			key.kind = ""
			if specializedTypes[key] {
				continue
			}
		}
		unique = append(unique, sym)
	}
	return unique
}

// mapQueryKindToSymbolKind maps tree-sitter query kinds to our symbol kinds.
func mapQueryKindToSymbolKind(queryKind string) string {
	switch queryKind {
	case "function":
		return KindFunction
	case "method":
		return KindMethod
	case "class":
		return KindClass
	case "interface":
		return KindInterface
	case "type":
		return KindType
	case "module":
		return KindType // Modules are treated as types
	case "constant":
		return KindConstant
	case "variable":
		return KindVariable
	default:
		return KindFunction
	}
}

// Utility functions used by extractWithQuery.

func (p *Parser) nodeText(node *tree_sitter.Node, content []byte) string {
	if node == nil {
		return ""
	}
	start := node.StartByte()
	end := node.EndByte()
	if end > uint(len(content)) {
		end = uint(len(content))
	}
	return string(content[start:end])
}

func (p *Parser) extractSignature(node *tree_sitter.Node, content []byte) string {
	// Extract from start of node to start of body (or end if no body)
	bodyNode := node.ChildByFieldName("body")
	if bodyNode != nil {
		start := node.StartByte()
		end := bodyNode.StartByte()
		sig := strings.TrimSpace(string(content[start:end]))
		// Remove trailing { if present
		sig = strings.TrimSuffix(sig, "{")
		return strings.TrimSpace(sig)
	}
	return p.nodeText(node, content)
}

func (p *Parser) extractPrecedingComment(node *tree_sitter.Node, content []byte) string {
	// Look for comment nodes before this node
	prev := node.PrevSibling()
	if prev == nil {
		return ""
	}

	nodeType := prev.Kind()
	if nodeType == "comment" || nodeType == "line_comment" || nodeType == "block_comment" {
		text := p.nodeText(prev, content)
		// Clean up comment markers
		text = strings.TrimPrefix(text, "//")
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		text = strings.TrimPrefix(text, "#")
		return strings.TrimSpace(text)
	}

	return ""
}

// SupportedLanguage returns true if the language is supported.
func (p *Parser) SupportedLanguage(lang string) bool {
	available := p.loader.Available()
	for _, name := range available {
		if name == lang {
			return true
		}
	}
	return false
}

// SupportedExtension returns true if the file extension is supported.
func SupportedExtension(ext string) bool {
	ext = strings.ToLower(ext)
	_, ok := grammar.DefaultPackRegistry().LangForExtension(ext)
	return ok
}

// SupportedFile returns true if the file is supported (by extension or filename).
func SupportedFile(filePath string) bool {
	reg := grammar.DefaultPackRegistry()
	ext := strings.ToLower(filepath.Ext(filePath))
	if _, ok := reg.LangForExtension(ext); ok {
		return true
	}
	base := filepath.Base(filePath)
	_, ok := reg.LangForFilename(base)
	return ok
}

// GetLanguageForFile returns the language for a file path, or empty string if unsupported.
func GetLanguageForFile(filePath string) string {
	return DetectLanguage(filePath, nil)
}

// ParseFileReferences parses a file and extracts references (call sites).
func (p *Parser) ParseFileReferences(filePath string) ([]*Reference, error) {
	content, lang, err := readAndDetectLang(filePath)
	if err != nil {
		return nil, err
	}
	if lang == "" {
		return nil, nil
	}
	return p.ParseContentReferences(content, lang, filePath)
}

// ParseContentReferences parses source code and extracts references.
func (p *Parser) ParseContentReferences(content []byte, lang, filePath string) ([]*Reference, error) {
	result, err := p.parseTree(content, lang, func(root *tree_sitter.Node) (interface{}, error) {
		if query := p.getRefQuery(lang); query != nil {
			return p.extractReferences(query, root, content, filePath, lang), nil
		}
		return nil, nil
	})
	if result == nil {
		return nil, err
	}
	return result.([]*Reference), err
}

// extractReferences extracts references using a tree-sitter query.
func (p *Parser) extractReferences(query *tree_sitter.Query, root *tree_sitter.Node, content []byte, filePath, lang string) []*Reference {
	var refs []*Reference
	seen := make(map[string]bool) // Dedupe by position

	// Pre-split content into lines for efficient per-reference context extraction
	contentLines := strings.Split(string(content), "\n")

	cursor := tree_sitter.NewQueryCursor()
	defer cursor.Close()

	// Build capture name index
	captureNames := query.CaptureNames()
	nameIndex := -1
	refIndexes := make(map[uint32]string) // capture index -> kind (call, type)

	for i, captureName := range captureNames {
		if captureName == "name" {
			nameIndex = i
		} else if strings.HasPrefix(captureName, "reference.") {
			kind := strings.TrimPrefix(captureName, "reference.")
			refIndexes[uint32(i)] = kind
		}
	}

	matches := cursor.Matches(query, root, content)
	for match := matches.Next(); match != nil; match = matches.Next() {
		var name string
		var refNode *tree_sitter.Node
		var kind string

		for _, capture := range match.Captures {
			if int(capture.Index) == nameIndex {
				name = capture.Node.Utf8Text(content)
				if refNode == nil {
					node := capture.Node
					refNode = &node
				}
			}
			if k, ok := refIndexes[capture.Index]; ok {
				node := capture.Node
				refNode = &node
				kind = k
			}
		}

		if name == "" || refNode == nil {
			continue
		}

		// Get position
		startPoint := refNode.StartPosition()
		line := int(startPoint.Row) + 1
		col := int(startPoint.Column)

		// Dedupe by position
		key := fmt.Sprintf("%s:%d:%d:%s", filePath, line, col, name)
		if seen[key] {
			continue
		}
		seen[key] = true

		// Map kind to our constants
		refKind := mapRefKind(kind)

		// Extract context (the line of code)
		lineContext := p.extractLineContext(contentLines, int(startPoint.Row))

		ref := &Reference{
			ID:         ulid.Make().String(),
			SymbolName: name,
			Kind:       refKind,
			FilePath:   filePath,
			Line:       line,
			Column:     col,
			Context:    lineContext,
			Language:   lang,
			CreatedAt:  time.Now(),
		}
		refs = append(refs, ref)
	}

	return refs
}

// mapRefKind maps tree-sitter reference kinds to our reference kinds.
func mapRefKind(queryKind string) string {
	switch queryKind {
	case "call":
		return RefKindCall
	case "type":
		return RefKindTypeRef
	case "import":
		return RefKindImport
	default:
		return RefKindCall
	}
}

// extractLineContext extracts the line of code at the given row.
func (p *Parser) extractLineContext(lines []string, row int) string {
	if row >= 0 && row < len(lines) {
		line := strings.TrimSpace(lines[row])
		// Truncate if too long
		if len(line) > 120 {
			line = line[:120] + "..."
		}
		return line
	}
	return ""
}
