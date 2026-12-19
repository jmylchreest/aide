package handler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalSource(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	for _, dir := range []string{root, outside} {
		if err := os.WriteFile(filepath.Join(dir, "source.go"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !localSource(root, "source.go") || localSource(root, ".") || localSource(root, "../source.go") {
		t.Fatal("unexpected file selection")
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
		t.Skip(err)
	}
	if localSource(root, filepath.Join("outside", "source.go")) {
		t.Fatal("followed an external link")
	}
}

func TestLangFromExt(t *testing.T) {
	tests := []struct {
		ext  string
		want string
	}{
		{".go", "go"},
		{".ts", "typescript"},
		{".tsx", "typescript"},
		{".js", "javascript"},
		{".jsx", "javascript"},
		{".mjs", "javascript"},
		{".cjs", "javascript"},
		{".rs", "rust"},
		{".py", "python"},
		{".rb", "ruby"},
		{".java", "java"},
		{".c", "c"},
		{".h", "c"},
		{".cpp", "cpp"},
		{".cc", "cpp"},
		{".cxx", "cpp"},
		{".hpp", "cpp"},
		{".css", "css"},
		{".html", "html"},
		{".htm", "html"},
		{".json", "json"},
		{".yaml", "yaml"},
		{".yml", "yaml"},
		{".toml", "toml"},
		{".md", "markdown"},
		{".sh", "shell"},
		{".bash", "shell"},
		{".zsh", "shell"},
		{".sql", "sql"},
		{".proto", "protobuf"},
		{".unknown", "text"},
		{"", "text"},
		{".GO", "go"}, // case insensitive
		{".Py", "python"},
	}
	for _, tt := range tests {
		t.Run(tt.ext, func(t *testing.T) {
			got := langFromExt(tt.ext)
			if got != tt.want {
				t.Errorf("langFromExt(%q) = %q, want %q", tt.ext, got, tt.want)
			}
		})
	}
}

func TestValidatePath(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		wantPath string
		wantErr  bool
	}{
		// Valid paths
		{
			name:     "simple file",
			path:     "main.go",
			wantPath: "main.go",
		},
		{
			name:     "nested file",
			path:     "pkg/handler/code.go",
			wantPath: filepath.FromSlash("pkg/handler/code.go"),
		},
		{
			name:     "with redundant slashes",
			path:     "pkg//handler///code.go",
			wantPath: filepath.FromSlash("pkg/handler/code.go"),
		},
		{
			name:     "with inner dot-dot that resolves within root",
			path:     "pkg/handler/../handler/code.go",
			wantPath: filepath.FromSlash("pkg/handler/code.go"),
		},

		// Path traversal attacks
		{
			name:    "absolute path",
			path:    "/etc/passwd",
			wantErr: true,
		},
		{
			name:    "leading dot-dot",
			path:    "../../../etc/passwd",
			wantErr: true,
		},
		{
			name:    "dot-dot only",
			path:    "..",
			wantErr: true,
		},
		{
			name:    "dot-dot with trailing slash",
			path:    "../",
			wantErr: true,
		},
		{
			name:    "encoded traversal that resolves to dot-dot prefix",
			path:    "../../etc/shadow",
			wantErr: true,
		},
		{
			name:    "sneaky dot-dot after clean",
			path:    "foo/../../..",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validatePath(tt.path)
			if tt.wantErr {
				if err == nil {
					t.Errorf("validatePath(%q) = %q, want error", tt.path, got)
				}
				return
			}
			if err != nil {
				t.Errorf("validatePath(%q) unexpected error: %v", tt.path, err)
				return
			}
			if got != tt.wantPath {
				t.Errorf("validatePath(%q) = %q, want %q", tt.path, got, tt.wantPath)
			}
		})
	}
}

func TestCheckoutSelector(t *testing.T) {
	for _, name := range []string{"aide", "my~project", "my~zzzzzzzzzzzzzzzz"} {
		if base, ok := splitCheckout(name); ok || base != name {
			t.Errorf("misidentified %q", name)
		}
		if base, ok := splitCheckout(name + "~0123456789abcdef"); !ok || base != name {
			t.Errorf("lost checkout for %q", name)
		}
	}
}

func TestReadSource(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "source.go")
	if err := os.WriteFile(path, make([]byte, maxSourceBytes), 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := readSource(root, "source.go"); err != nil || len(data) != maxSourceBytes {
		t.Fatalf("read %d bytes: %v", len(data), err)
	}
	if err := os.Truncate(path, maxSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"source.go", "."} {
		if _, err := readSource(root, name); err == nil {
			t.Fatalf("unexpectedly read %q", name)
		}
	}
	outside := filepath.Join(t.TempDir(), "external.go")
	if err := os.WriteFile(outside, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.go")); err != nil {
		t.Skip(err)
	}
	if _, err := readSource(root, "link.go"); err == nil {
		t.Fatal("followed an external link")
	}
}
