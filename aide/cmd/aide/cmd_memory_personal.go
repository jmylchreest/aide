package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func extractMemoryLayer(args []string) (string, []string, error) {
	var layer string
	var hasPersonalStore bool
	rest := make([]string, 0, len(args))
	for i, arg := range args {
		if arg == "--" {
			rest = append(rest, args[i:]...)
			break
		}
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
		hasPersonalStore = hasPersonalStore || arg == "--personal-store" || strings.HasPrefix(arg, "--personal-store=")
		rest = append(rest, arg)
	}
	if hasPersonalStore && layer != "personal" {
		return "", nil, errors.New("--personal-store requires --layer=personal")
	}
	return layer, rest, nil
}

func personalMemoryCommand(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		printMemoryUsage()
		return nil
	}
	switch args[0] {
	case "add":
		return personalMemoryAdd(args[1:])
	case "list":
		return personalMemoryList(args[1:])
	default:
		return fmt.Errorf("%q is not a personal memory command; use add or list", args[0])
	}
}

func personalMemoryAdd(args []string) error {
	var input personalcontext.MemoryAddInput
	var contentSet bool
	for i := 0; i < len(args); i++ {
		arg := args[i]
		key, value, _ := strings.Cut(arg, "=")
		switch key {
		case "--personal-store":
			if value == "" || input.StoreID != "" {
				return errors.New("supply one nonempty --personal-store=ID")
			}
			input.StoreID = value
		case "--category":
			if value == "" || input.Category != "" {
				return errors.New("supply one nonempty --category=TYPE")
			}
			input.Category = memory.Category(value)
		case "--tags":
			if arg == key || input.Tags != nil {
				return errors.New("use --tags=a,b once")
			}
			input.Tags = []string{}
			if value != "" {
				for _, tag := range strings.Split(value, ",") {
					input.Tags = append(input.Tags, strings.TrimSpace(tag))
				}
			}
		default:
			if arg == "--" && i+2 == len(args) {
				i++
				arg = args[i]
			} else if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown personal memory add argument %q", arg)
			}
			if contentSet {
				return errors.New("supply one quoted memory body")
			}
			input.Content, contentSet = arg, true
		}
	}
	result, err := loom.AddMemory(&input)
	if err != nil {
		return err
	}
	fmt.Printf("Added personal memory: %s in store %s\n", result.ID, result.StoreID)
	return nil
}

func personalMemoryList(args []string) error {
	var storeID, project string
	for _, arg := range args {
		key, value, _ := strings.Cut(arg, "=")
		switch key {
		case "--personal-store":
			if value == "" || storeID != "" {
				return errors.New("supply one nonempty --personal-store=ID")
			}
			storeID = value
		case "--project":
			if value == "" || project != "" {
				return errors.New("supply one nonempty --project=NAME")
			}
			project = value
		default:
			if arg != "--format=json" {
				return fmt.Errorf("unknown personal memory list argument %q", arg)
			}
		}
	}
	if !loom.Enabled() {
		return errors.New("set loom.enabled=true in the user AIDE config to read personal memories")
	}
	if storeID != "" {
		if err := loom.CheckStore(storeID); err != nil {
			return err
		}
	}
	read, _ := loom.Read()
	records := []personalcontext.Record{}
	for _, record := range read.Records {
		if record.Kind == "memory" && record.SourceScope == memory.DecisionScopePersonal &&
			(storeID == "" || record.StoreID == storeID) &&
			(project == "" || personalcontext.HasProjectTag(record.Tags, project)) {
			records = append(records, record)
		}
	}
	if wantJSON(args) {
		return printJSON(records)
	}
	for _, diagnostic := range read.Diagnostics {
		fmt.Fprintln(os.Stderr, diagnostic)
	}
	for _, record := range records {
		fmt.Printf("%s [%s] (%s): %s\n", record.Memory.ID, record.Memory.Category, record.SourceID, record.Content)
	}
	return nil
}
