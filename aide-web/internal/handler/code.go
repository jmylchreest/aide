package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"
	"github.com/jmylchreest/aide/aide-web/internal/instance"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
)

// CodeStatsOutput is the response body for APIListCode.
type CodeStatsOutput struct {
	Body struct {
		Available bool `json:"available"`
	}
}

// CodeSearchJSON returns JSON symbol search results.
func (h *Handler) CodeSearchJSON(w http.ResponseWriter, r *http.Request) {
	project, _ := url.PathUnescape(chi.URLParam(r, "project"))
	inst, release, err := h.analysisInstance(project)
	if err != nil {
		http.Error(w, `{"symbols":[]}`, http.StatusNotFound)
		return
	}
	defer release()
	query := r.URL.Query().Get("q")
	if query == "" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"symbols":[]}`)
		return
	}
	client := inst.Client()
	if client == nil {
		http.Error(w, "Instance not connected", http.StatusServiceUnavailable)
		return
	}
	limit := int32(100)
	if query == "*" {
		limit = 10000 // Browsing is a preview. Text queries search the full index.
	}
	var symbols []*grpcapi.Symbol
	if file := r.URL.Query().Get("file"); file != "" {
		// The file RPC can parse on a cache miss. Only pass local source files.
		if !localSource(inst.ProjectRoot(), file) {
			http.Error(w, "Invalid source file", http.StatusBadRequest)
			return
		}
		resp, err := client.Code.Symbols(r.Context(), &grpcapi.CodeSymbolsRequest{FilePath: file})
		if err != nil {
			http.Error(w, "File symbols unavailable", http.StatusUnprocessableEntity)
			return
		}
		symbols = resp.Symbols
	} else {
		resp, err := client.Code.Search(r.Context(), &grpcapi.CodeSearchRequest{
			Query: query, Limit: limit,
			Kind: r.URL.Query().Get("kind"), Language: r.URL.Query().Get("language"),
		})
		if err != nil {
			http.Error(w, "Symbol search unavailable", http.StatusBadGateway)
			return
		}
		symbols = resp.Symbols
	}
	w.Header().Set("Content-Type", "application/json")
	type symbol struct {
		Name      string `json:"name"`
		Kind      string `json:"kind"`
		Language  string `json:"language"`
		File      string `json:"file"`
		Line      int    `json:"line"`
		Signature string `json:"signature"`
	}
	rows := make([]symbol, 0, len(symbols))
	for _, s := range symbols {
		rows = append(rows, symbol{s.Name, s.Kind, s.Language, s.FilePath, int(s.StartLine), s.Signature})
	}
	_ = json.NewEncoder(w).Encode(struct {
		Symbols []symbol `json:"symbols"`
	}{rows})

}

func localSource(root, file string) bool {
	if !filepath.IsLocal(file) {
		return false
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	path, err := filepath.EvalSymlinks(filepath.Join(base, file))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// TopReferencedSymbolItem is one row of APICodeTopReferences.
type TopReferencedSymbolItem struct {
	Symbol string `json:"symbol"`
	Count  int    `json:"count"`
	Kind   string `json:"kind,omitempty"`
	File   string `json:"file,omitempty"`
}

// TopReferencesOutput is the response body for APICodeTopReferences.
type TopReferencesOutput struct {
	Body struct {
		Symbols []TopReferencedSymbolItem `json:"symbols"`
	}
}

// APICodeTopReferences ranks symbols by call-site count — the survey graph
// view offers these as starting points.
func (h *Handler) APICodeTopReferences(ctx context.Context, input *struct {
	Project string `path:"project"`
	Limit   int    `query:"limit" minimum:"1" maximum:"50" default:"10"`
	Kind    string `query:"kind"`
}) (*TopReferencesOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	cs := inst.CodeStore()
	if cs == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}
	rows, err := cs.TopReferencedSymbols(input.Limit, input.Kind)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	out := &TopReferencesOutput{}
	for _, r := range rows {
		out.Body.Symbols = append(out.Body.Symbols, TopReferencedSymbolItem{
			Symbol: r.Symbol,
			Count:  r.Count,
			Kind:   r.Kind,
			File:   r.File,
		})
	}
	return out, nil
}

// APIListCode returns code index availability for an instance.
func (h *Handler) APIListCode(ctx context.Context, input *struct {
	Project string `path:"project"`
}) (*CodeStatsOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	out := &CodeStatsOutput{}
	out.Body.Available = inst.Status() == instance.StatusConnected
	return out, nil
}

// CodeIndexOutput is the response body for APIRunCodeIndex.
type CodeIndexOutput struct {
	Body struct {
		FilesIndexed   int32 `json:"files_indexed"`
		SymbolsIndexed int32 `json:"symbols_indexed"`
		FilesSkipped   int32 `json:"files_skipped"`
	}
}

// APIRunCodeIndex triggers a code index on the instance and returns stats.
func (h *Handler) APIRunCodeIndex(ctx context.Context, input *struct {
	Project string `path:"project"`
}) (*CodeIndexOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()
	client := inst.Client()
	if client == nil {
		return nil, huma.Error503ServiceUnavailable("instance not connected")
	}
	stream, err := client.Code.Index(ctx, &grpcapi.CodeIndexRequest{})
	if err != nil {
		return nil, huma.Error500InternalServerError(fmt.Sprintf("index failed: %v", err))
	}
	out := &CodeIndexOutput{}
	for {
		ev, err := stream.Recv()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, huma.Error500InternalServerError(fmt.Sprintf("index failed: %v", err))
		}
		if s, ok := ev.Event.(*grpcapi.CodeIndexEvent_Summary); ok {
			out.Body.FilesIndexed = s.Summary.FilesIndexed
			out.Body.SymbolsIndexed = s.Summary.SymbolsIndexed
			out.Body.FilesSkipped = s.Summary.FilesSkipped
		}
	}
}

// ReadFileOutput is the response body for APIReadFile.
type ReadFileOutput struct {
	Body struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Language string `json:"language"`
		Lines    int    `json:"lines"`
	}
}

// APIReadFile reads a file from the instance's project root (read-only).
func (h *Handler) APIReadFile(ctx context.Context, input *struct {
	Project string `path:"project"`
	Path    string `query:"path" required:"true"`
}) (*ReadFileOutput, error) {
	inst, release, scopeErr := h.analysisInstance(input.Project)
	if scopeErr != nil {
		return nil, scopeErr
	}
	defer release()

	clean, err := validatePath(input.Path)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	data, err := readSource(inst.ProjectRoot(), clean)
	if err != nil {
		return nil, err
	}

	content := string(data)
	lineCount := strings.Count(content, "\n")
	if len(content) > 0 && content[len(content)-1] != '\n' {
		lineCount++
	}

	out := &ReadFileOutput{}
	out.Body.Path = clean
	out.Body.Content = content
	out.Body.Language = langFromExt(filepath.Ext(clean))
	out.Body.Lines = lineCount
	return out, nil
}

func validatePath(reqPath string) (string, error) {
	if !filepath.IsLocal(reqPath) {
		return "", fmt.Errorf("invalid path")
	}
	return filepath.Clean(reqPath), nil
}

const maxSourceBytes = 500 * 1024

func readSource(root, path string) ([]byte, error) {
	// Resolve links inside the selected checkout even if the tree changes
	// between checking the file type and opening it.
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, huma.Error404NotFound("checkout unavailable")
	}
	defer func() { _ = dir.Close() }()
	info, err := dir.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, huma.Error404NotFound("file not found")
	}
	f, err := dir.Open(path)
	if err != nil {
		return nil, huma.Error404NotFound("file not found")
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSourceBytes+1))
	if err != nil {
		return nil, huma.Error404NotFound("file not found")
	}
	if len(data) > maxSourceBytes {
		return nil, huma.Error400BadRequest("file too large (>500KB)")
	}
	return data, nil
}

func langFromExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".rb":
		return "ruby"
	case ".java":
		return "java"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp":
		return "cpp"
	case ".css":
		return "css"
	case ".html", ".htm":
		return "html"
	case ".json":
		return "json"
	case ".yaml", ".yml":
		return "yaml"
	case ".toml":
		return "toml"
	case ".md":
		return "markdown"
	case ".sh", ".bash", ".zsh":
		return "shell"
	case ".sql":
		return "sql"
	case ".proto":
		return "protobuf"
	default:
		return "text"
	}
}
