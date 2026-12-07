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

func personalDecisionWrite(command string, args []string) error {
	var input personalcontext.ApplyInput
	switch command {
	case "set-personal":
		parsed, err := parseDecisionSet(args, command)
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
		if err := d.DecisionContext.Validate(d.Topic); err != nil {
			return err
		}
		d.CreatedAt = time.Now()
		input = personalcontext.ApplyInput{
			Markdown: string(contextshare.MarshalDecision(&d)), InheritContext: parsed.Context == nil,
			InheritPrecedence: parsed.Precedence == nil, InheritTags: !tagsSet,
		}
	case "import-personal":
		if len(args) != 1 {
			return errors.New("usage: aide decision import-personal FILE|-")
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
	result, err := loom.Apply(input)
	if err != nil {
		return err
	}
	if result.Status == "exists" {
		fmt.Printf("Personal decision revision already exists for %s\n", result.Topic)
	} else {
		fmt.Printf("Saved personal decision %s\n", result.Topic)
	}
	return nil
}
