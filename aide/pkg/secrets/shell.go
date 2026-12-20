package secrets

import (
	"bytes"
	"path"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Only the command name is used for discovery. Never use an argument
// regex to decide whether a complete shell command deserves parsing.
var curlCommand = regexp.MustCompile(`(?i)\bcurl(?:\.exe)?(?::[\w.-]+)?['"]?(?:[ \t]|\\\r?\n)`)
var possibleUserOption = regexp.MustCompile(`(?:--(?:proxy-)?user\b|-[a-zA-Z0-9]*[uU])`)

func curlMatches(data []byte) []Match {
	var hits []Match
	for offset, line := 0, 1; offset < len(data); {
		loc := curlCommand.FindIndex(data[offset:])
		if loc == nil {
			break
		}
		candidate := offset + loc[0]
		start := offset + bytes.LastIndexByte(data[offset:candidate], '\n') + 1
		line += bytes.Count(data[offset:start], []byte("\n"))
		end := commandEnd(data, candidate)
		// A Markdown code span is an independent command inside prose.
		if inlineCode(data[start:candidate]) {
			start += bytes.LastIndexByte(data[start:candidate], '`') + 1
			if i := bytes.IndexByte(data[start:end], '`'); i >= 0 {
				end = start + i
			}
		}
		column := start - bytes.LastIndexByte(data[:start], '\n')
		cmd := data[start:end]
		file, err := syntax.NewParser(syntax.KeepComments(true)).Parse(bytes.NewReader(cmd), "")
		if err != nil {
			// Parser diagnostics can contain user input. Emit only a safe finding.
			if possibleUserOption.Match(cmd) {
				hits = append(hits, curlHit(-1, -1, line, 1))
			}
		} else {
			syntax.Walk(file, func(node syntax.Node) bool {
				switch n := node.(type) {
				case *syntax.CallExpr:
					found := curlOptions(cmd, curlArguments(n.Args), start, line)
					for i := range found {
						if found[i].Line == line {
							found[i].Column += column - 1
						}
					}
					hits = append(hits, found...)
				case *syntax.Comment:
					// Resume discovery inside the comment. An example here is
					// independent of the command that preceded the hash.
					pos := start + int(n.Hash.Offset()) + 1
					for pos < end && (data[pos] == '#' || data[pos] == ' ' || data[pos] == '\t') {
						pos++
					}
					if pos < end {
						end = pos
					}
				}
				return true
			})
		}
		offset = end
		line += bytes.Count(data[start:end], []byte("\n"))
	}
	return hits
}

// Read only the literal prefix. Expansions may follow an attached option
// but must never be evaluated to identify an executable or option.
// Mark the first expansion so an attached value cannot be mistaken
// for a bare flag that consumes the next option.
func literalPrefix(w *syntax.Word) string {
	var b strings.Builder
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return b.String() + "\x00"
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return b.String() + "\x00"
			}
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok {
					return b.String() + "\x00"
				}
				b.WriteString(lit.Value)
			}
		default:
			return b.String() + "\x00"
		}
	}
	return b.String()
}

// kubectl allows flags on either side of the pod name. Only the
// command after the separator belongs to the container.
func kubectlCommand(words []*syntax.Word) []*syntax.Word {
	exec := false
	for i, w := range words {
		switch literalPrefix(w) {
		case "exec":
			exec = true
		case "--":
			if exec {
				return words[i+1:]
			}
			return nil
		}
	}
	return nil
}

// Docker and Podman run options end at the image. An explicit entrypoint
// replaces the image command, while exec always names a container first.
func containerCommand(words []*syntax.Word) ([]*syntax.Word, bool) {
	var mode string
	for len(words) > 0 {
		mode = literalPrefix(words[0])
		words = words[1:]
		if mode == "exec" || mode == "run" {
			break
		}
	}
	entrypoint := ""
	for len(words) > 0 {
		arg := literalPrefix(words[0])
		if !strings.HasPrefix(arg, "-") {
			break
		}
		words = words[1:]
		if arg == "--" {
			break
		}
		flag, value, attached := strings.Cut(arg, "=")
		switch flag {
		case "--name", "-u", "--user", "-e", "--env", "--env-file", "-w", "--workdir",
			"--network", "--net", "-v", "--volume", "--mount", "--entrypoint", "-p", "--publish",
			"--platform", "--pull", "--hostname", "-h", "--label", "-l", "--add-host", "--dns",
			"--cap-add", "--cap-drop", "--security-opt", "--device", "--userns", "--group-add",
			"--memory", "-m", "--cpus", "--cpu-shares", "-c":
			if !attached {
				if len(words) == 0 {
					return nil, false
				}
				value = literalPrefix(words[0])
				words = words[1:]
			}
			if flag == "--entrypoint" {
				entrypoint = value
			}
		}
	}
	if len(words) == 0 {
		return nil, false
	}
	image := literalPrefix(words[0])
	args := words[1:]
	if mode == "exec" {
		return args, false
	}
	if entrypoint != "" {
		return args, isCurl(entrypoint)
	}
	return args, isCurlImage(image)
}

func isCurl(token string) bool {
	switch strings.ToLower(path.Base(token)) {
	case "curl", "curl.exe":
		return true
	}
	return false
}

func isCurlImage(arg string) bool {
	image, _, _ := strings.Cut(path.Base(arg), ":")
	return image == "curl" && strings.Contains(arg, "/")
}

func curlArguments(words []*syntax.Word) []*syntax.Word {
	wrapper := false
	for len(words) > 0 {
		token := literalPrefix(words[0])
		words = words[1:]
		if isCurl(token) {
			return words
		}
		switch strings.ToLower(path.Base(token)) {
		case "command", "sudo", "env", "exec":
			wrapper = true
		case "kubectl":
			words = kubectlCommand(words)
			wrapper = false
		case "docker", "podman":
			var curl bool
			words, curl = containerCommand(words)
			if curl {
				return words
			}
			wrapper = false
		case "git":
			return nil
		}
		if strings.HasPrefix(token, "-") && !wrapper && token != "-" {
			return nil
		}
	}
	return nil
}

// Include escaped newlines without removing bytes. AST offsets must still
// point into the original memory, decision or source file.
func commandEnd(data []byte, start int) int {
	for start < len(data) {
		i := bytes.IndexByte(data[start:], '\n')
		if i < 0 {
			return len(data)
		}
		end := start + i
		if !bytes.HasSuffix(bytes.TrimSuffix(data[start:end], []byte("\r")), []byte("\\")) {
			return end
		}
		start = end + 1
	}
	return len(data)
}

func curlHit(start, end, line, column int) Match {
	return Match{RuleID: "aide.generic.userpass", RuleName: "Curl user and password", Line: line, Column: column, start: start, end: end, capture: interval{start, end}}
}

var curlCredentials = [...]struct {
	short byte
	long  string
}{
	{'u', "--user"},
	{'U', "--proxy-user"},
}

func userOptionSize(arg string) int {
	if strings.HasPrefix(arg, "--") {
		name, _, attached := strings.Cut(arg, "=")
		for _, opt := range curlCredentials {
			if name == opt.long {
				if attached {
					return len(name) + 1
				}
				return len(name)
			}
		}
		return 0
	}
	if !strings.HasPrefix(arg, "-") {
		return 0
	}
	for i := 1; i < len(arg); i++ {
		for _, opt := range curlCredentials {
			if arg[i] == opt.short {
				return i + 1
			}
		}
		// A short option taking a value ends its cluster. For example,
		// -su takes a user while -duser:group supplies a request body.
		if strings.IndexByte("AbcCdDeEFHKmoPQrtTwxXyYz", arg[i]) >= 0 {
			return 0
		}
	}
	return 0
}

// Map a literal option back to its source bytes. A quote enclosing the
// entire option and value belongs to the credential parser. A quote
// enclosing only the option belongs to the prefix.
func attachedValue(word *syntax.Word, raw []byte, prefix string) int {
	if bytes.HasPrefix(raw, []byte(prefix)) {
		return len(prefix)
	}
	if len(word.Parts) == 1 {
		// The password parser checks the entire quoted word.
		return 0
	}
	// Only skip complete literal parts or an exact unquoted prefix.
	for _, p := range word.Parts {
		offset := int(p.Pos().Offset() - word.Pos().Offset())
		if bytes.HasPrefix(raw[offset:], []byte(prefix)) {
			return offset + len(prefix)
		}
		value := literalPrefix(&syntax.Word{Parts: []syntax.WordPart{p}})
		if value == "" || !strings.HasPrefix(prefix, value) {
			return -1
		}
		prefix = prefix[len(value):]
	}
	return -1
}

func curlOptions(cmd []byte, args []*syntax.Word, base, line int) []Match {
	var hits []Match
	for i := 0; i < len(args); i++ {
		word := args[i]
		start, end := int(word.Pos().Offset()), int(word.End().Offset())
		token := literalPrefix(word)
		if token == "--" {
			break
		}
		n := userOptionSize(token)
		if n == 0 {
			continue
		}
		if n == len(token) && !strings.HasSuffix(token, "=") {
			if i+1 == len(args) {
				hits = append(hits, curlHit(-1, -1, line+int(word.Pos().Line())-1, 1))
				break
			}
			i++
			word = args[i]
			start, end = int(word.Pos().Offset()), int(word.End().Offset())
		} else {
			shift := attachedValue(word, cmd[start:end], token[:n])
			if shift < 0 {
				hits = append(hits, curlHit(-1, -1, line+int(word.Pos().Line())-1, 1))
				continue
			}
			start += shift
		}
		arg := cmd[start:end]
		if !bytes.ContainsRune(arg, ':') {
			continue // Username only, curl prompts for the password.
		}
		lo, hi := passwordSpan(arg)
		row := line + int(word.Pos().Line()) - 1
		if lo < 0 {
			hits = append(hits, curlHit(-1, -1, row, int(word.Pos().Col())))
			continue
		}
		if !safeReference(arg[lo:hi]) {
			hits = append(hits, curlHit(base+start+lo, base+start+hi, row, int(word.Pos().Col())+start-int(word.Pos().Offset())+lo))
		}
	}
	return hits
}

func passwordSpan(arg []byte) (int, int) {
	// Parse the value without any attached option prefix so all offsets
	// are relative to the credential. Never expand or evaluate shell code.
	for word, err := range syntax.NewParser().WordsSeq(bytes.NewReader(arg)) {
		if err != nil || word.Pos().Offset() != 0 || int(word.End().Offset()) != len(arg) {
			return -1, -1
		}
		return passwordPart(arg, word.Parts)
	}
	return -1, -1
}

func passwordPart(arg []byte, parts []syntax.WordPart) (int, int) {
	colon := bytes.IndexByte(arg, ':')
	if colon < 0 || bytes.ContainsRune(arg, '\\') {
		return -1, -1
	}
	start, end := colon+1, len(arg)
	// Accept a single user:password word or a quoted password after a
	// literal user:. Other concatenations have no reliable single span.
	switch len(parts) {
	case 1:
	case 2:
		if _, ok := parts[0].(*syntax.Lit); !ok || int(parts[0].End().Offset()) != start {
			return -1, -1
		}
	default:
		return -1, -1
	}
	last := parts[len(parts)-1]
	switch q := last.(type) {
	case *syntax.SglQuoted:
		if q.Dollar {
			return -1, -1
		}
	case *syntax.DblQuoted:
		if q.Dollar {
			return -1, -1
		}
	case *syntax.Lit, *syntax.ParamExp:
		if len(parts) == 2 && !safeReference(arg[start:]) {
			return -1, -1
		}
	default:
		return -1, -1
	}
	if arg[0] == '"' || arg[0] == '\'' {
		end--
	} else if start < end && (arg[start] == '"' || arg[start] == '\'') {
		start++
		end--
	}
	if start >= end || bytes.ContainsAny(arg[start:end], " \t\r\n") {
		return -1, -1
	}
	return start, end
}
