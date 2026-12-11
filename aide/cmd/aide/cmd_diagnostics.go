package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"google.golang.org/protobuf/encoding/protojson"
)

const diagnosticsUsage = "Usage: aide diagnostics start [--addr 127.0.0.1:0] [--for 15m] | status | snapshot | stop"

func cmdDiagnostics(dbPath string, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(diagnosticsUsage)
		return nil
	}
	req := &grpcapi.DiagnosticsRequest{Action: args[0]}
	fs := flag.NewFlagSet("diagnostics "+args[0], flag.ContinueOnError)
	switch req.Action {
	case "start":
		fs.StringVar(&req.Address, "addr", "", "loopback listen address")
		duration := fs.Duration("for", 0, "duration before disarm (0 means until stopped)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		req.DurationNs = int64(*duration)
	case "stop", "status", "snapshot":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%s", diagnosticsUsage)
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("%s", diagnosticsUsage)
	}
	client, err := grpcapi.NewClientForDB(dbPath)
	if err != nil {
		return fmt.Errorf("connect to running project daemon: %w", err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result, err := client.Diagnostics.Control(ctx, req)
	if err != nil {
		return err
	}
	data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitDefaultValues: true, Indent: "  "}).Marshal(result)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, string(data))
	return err
}
