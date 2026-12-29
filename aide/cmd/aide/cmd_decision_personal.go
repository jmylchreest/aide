package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

// Routing flags may lead the verb or follow its positional arguments. Preserve
// positional text such as a decision whose entire value starts with --layer.
func decisionOptions(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "set":
		return args[min(3, len(args)):]
	case "search", "get", "import", "history", "delete", "adopt":
		return args[min(2, len(args)):]
	default:
		return args[1:]
	}
}

func extractDecisionLayer(args []string) (string, []string, error) {
	var layer string
	rest := make([]string, 0, len(args))
	positional := 0
	for _, arg := range args {
		if positional == 0 {
			if value, ok := strings.CutPrefix(arg, "--layer="); ok {
				if layer != "" || (value != "personal" && value != "project") {
					return "", nil, errors.New("expected one --layer=project or --layer=personal")
				}
				layer = value
				continue
			}
			if arg == "--layer" {
				return "", nil, errors.New("use --layer=project or --layer=personal")
			}
		}
		if len(rest) == 0 {
			switch arg {
			case "set", "set-personal":
				positional = 2
			case "search", "get", "import", "import-personal", "history", "delete", "adopt":
				positional = 1
			}
		} else if positional > 0 {
			positional--
		}
		rest = append(rest, arg)
	}
	if len(rest) > 0 {
		switch rest[0] {
		case "search":
			if layer != "" {
				return "", nil, errors.New("decision search covers effective decisions. Omit --layer or use decision list for one layer")
			}
		case "set-personal", "import-personal":
			if layer == "project" {
				return "", nil, errors.New("personal decision commands require the personal layer")
			}
			rest[0] = strings.TrimSuffix(rest[0], "-personal")
			layer = "personal"
		}
	}
	return layer, rest, nil
}

func personalDecisionCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: aide decision --layer=personal <set|import|get|list>")
	}
	command, args := args[0], args[1:]
	required := 0
	switch command {
	case "set":
		required = 2
	case "import", "get":
		required = 1
	case "list":
	default:
		return fmt.Errorf("%q is not a personal decision command; use set, import, get, or list", command)
	}
	if len(args) < required {
		return fmt.Errorf("missing arguments for personal decision %s", command)
	}
	storeID, filter := "", ""
	remaining := append([]string{}, args[:required]...)
	for _, arg := range args[required:] {
		if value, ok := strings.CutPrefix(arg, "--personal-store="); ok {
			if storeID != "" || value == "" {
				return errors.New("supply one nonempty --personal-store ID")
			}
			storeID = value
		} else if value, ok := strings.CutPrefix(arg, "--project="); ok && (command == "list" || command == "get") {
			if filter != "" || value == "" {
				return errors.New("supply one nonempty --project filter")
			}
			filter = value
		} else {
			remaining = append(remaining, arg)
		}
	}
	switch command {
	case "set", "import":
		return personalDecisionWrite(command, remaining, storeID)
	default:
		return personalDecisionRead(command, remaining, storeID, filter, required)
	}
}

func personalDecisionRead(command string, args []string, storeID, projectFilter string, required int) error {
	topic := ""
	if command == "get" {
		topic = args[0]
	}
	for _, arg := range args[required:] {
		if arg != "--format=json" {
			return fmt.Errorf("unknown personal decision read argument %q", arg)
		}
	}
	if !loom.Enabled() {
		return errors.New("set loom.enabled=true in the user AIDE config to read personal decisions")
	}
	if storeID != "" {
		if err := loom.CheckStore(storeID); err != nil {
			return err
		}
	}
	read, _ := loom.Read()
	records := []personalcontext.Record{}
	for _, record := range read.Records {
		if record.Kind != "decision" || record.SourceScope != "personal" ||
			(topic != "" && record.Topic != topic) || (storeID != "" && record.StoreID != storeID) ||
			(projectFilter != "" && !personalcontext.HasProjectTag(record.Tags, projectFilter)) {
			continue
		}
		records = append(records, record)
	}
	if wantJSON(args) {
		return printJSON(records)
	}
	for _, diagnostic := range read.Diagnostics {
		fmt.Fprintln(os.Stderr, diagnostic)
	}
	for _, record := range records {
		fmt.Printf("%s (%s): %s\n", record.Topic, record.SourceID, record.Content)
	}
	return nil
}

func personalDecisionWrite(command string, args []string, storeID string) error {
	var input personalcontext.ApplyInput
	switch command {
	case "set":
		parsed, err := parseDecisionSet(args, "--layer=personal set")
		if err != nil {
			return err
		}
		d := parsed.Decision
		if len(d.Topic) > 128 || strings.TrimSpace(d.Topic) != d.Topic || d.Topic == "" || strings.ContainsAny(d.Topic, "\r\n\t") ||
			strings.TrimSpace(d.Decision) == "" || strings.ContainsAny(d.Decision+d.DecidedBy, "\r\n") {
			return errors.New("supply a personal decision topic and single-line decision text and byline")
		}
		for _, ref := range d.References {
			if strings.ContainsAny(ref, "\r\n") {
				return errors.New("personal decision references must be single-line")
			}
		}
		if parsed.Precedence != nil {
			d.Precedence = *parsed.Precedence
		}
		if parsed.Context != nil {
			d.DecisionContext = *parsed.Context
		}
		tagsSet := false
		for _, arg := range args[2:] {
			if tags, found := strings.CutPrefix(arg, "--tags="); found {
				tagsSet = true
				if tags != "" {
					for _, tag := range strings.Split(tags, ",") {
						d.Tags = append(d.Tags, strings.TrimSpace(tag))
					}
				}
			}
		}
		if err := d.ValidateMetadata(); err != nil {
			return err
		}
		if err := d.Validate(d.Topic); err != nil {
			return err
		}
		d.CreatedAt = time.Now()
		input = personalcontext.ApplyInput{
			Markdown: string(contextshare.MarshalDecision(&d)), InheritContext: parsed.Context == nil,
			InheritPrecedence: parsed.Precedence == nil, InheritTags: !tagsSet,
		}
	case "import":
		if len(args) != 1 {
			return errors.New("usage: aide decision --layer=personal import FILE|-")
		}
		var source io.Reader = os.Stdin
		if args[0] != "-" {
			f, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer f.Close()
			source = f
		}
		data, err := io.ReadAll(io.LimitReader(source, personalcontext.MaxDecisionMarkdown+1))
		if err != nil {
			return err
		}
		input = personalcontext.ApplyInput{Markdown: string(data), Import: true}
	}
	input.StoreID = storeID
	result, err := loom.Apply(input)
	if err != nil {
		return err
	}
	if result.Status == "exists" {
		fmt.Printf("Personal decision revision already exists for %s in store %s\n", result.Topic, result.StoreID)
	} else {
		fmt.Printf("Saved personal decision %s in store %s\n", result.Topic, result.StoreID)
	}
	return nil
}
