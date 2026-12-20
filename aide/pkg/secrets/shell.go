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
var curlCommand = regexp.MustCompile(`(?i)\bcurl(?:\.exe)?[ \t]`)
var possibleUserOption = regexp.MustCompile(`(?:--user\b|-[a-zA-Z0-9]*u)`)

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
			start = candidate
			if i := bytes.IndexByte(data[start:end], '`'); i >= 0 {
				end = start + i
			}
		} else if bytes.Contains(data[start:candidate], []byte("#")) {
			// Shell comments often contain example commands. Parsing from
			// the comment marker would discard them before the AST walk.
			start = candidate
		}
		cmd := data[start:end]
		file, err := syntax.NewParser().Parse(bytes.NewReader(cmd), "")
		if err != nil {
			// Parser diagnostics can contain user input. Emit only a safe finding.
			if possibleUserOption.Match(cmd) {
				hits = append(hits, curlHit(-1, -1, line, 1))
			}
		} else {
			syntax.Walk(file, func(node syntax.Node) bool {
				call, ok := node.(*syntax.CallExpr)
				if ok {
					hits = append(hits, curlOptions(cmd, curlArguments(call.Args), start, line)...)
				}
				return true
			})
		}
		offset = start + len(cmd)
		line += bytes.Count(cmd, []byte("\n"))
	}
	return hits
}

// Interpret options only in their own call. An argument such as a
// container name must not turn a Docker or Git invocation into curl.
func curlArguments(words []*syntax.Word) []*syntax.Word {
	// A fragment may start with prose or a wrapper such as sudo -u root.
	// An earlier option on a different executable makes curl an argument,
	// as in docker run --name curl --user 1000:1000.
	wrapper := false
	for i, w := range words {
		token := w.Lit()
		switch strings.ToLower(path.Base(token)) {
		case "curl", "curl.exe":
			return words[i+1:]
		case "command", "sudo", "env", "exec":
			wrapper = true
		case "docker", "podman", "git":
			if i == 0 || wrapper {
				return nil
			}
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

// A short option taking a value ends its cluster. For example, -su
// takes a user while -duser:group supplies a request body.
func userOptionSize(arg string) int {
	switch {
	case arg == "--user":
		return len(arg)
	case strings.HasPrefix(arg, "--user="):
		return len("--user=")
	case !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--"):
		return 0
	}
	for i := 1; i < len(arg); i++ {
		switch arg[i] {
		case 'u':
			return i + 1
		case 'A', 'b', 'c', 'C', 'd', 'D', 'e', 'E', 'F', 'H', 'K', 'm', 'o', 'P', 'Q', 'r', 't', 'T', 'U', 'w', 'x', 'X', 'y', 'Y', 'z':
			return 0
		}
	}
	return 0
}

func curlOptions(cmd []byte, args []*syntax.Word, base, line int) []Match {
	var hits []Match
	for i := 0; i < len(args); i++ {
		word := args[i]
		start, end := int(word.Pos().Offset()), int(word.End().Offset())
		token := string(cmd[start:end])
		if token == "--" {
			break
		}
		n := userOptionSize(token)
		if n == 0 {
			continue
		}
		start += n
		if start == end {
			if i+1 == len(args) {
				hits = append(hits, curlHit(-1, -1, line+int(word.Pos().Line())-1, 1))
				break
			}
			i++
			word = args[i]
			start, end = int(word.Pos().Offset()), int(word.End().Offset())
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
			hits = append(hits, curlHit(base+start+lo, base+start+hi, row, int(word.Pos().Col())+lo))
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
