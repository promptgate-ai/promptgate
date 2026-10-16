// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command loadgen drives closed-loop HTTP load and prints latency and
// time-to-first-byte percentiles. See bench/README.md for usage.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/bench/loadgen"
)

type headerFlags http.Header

func (h headerFlags) String() string { return "" }

func (h headerFlags) Set(v string) error {
	k, val, ok := strings.Cut(v, ":")
	if !ok {
		return fmt.Errorf("header %q: want 'Name: value'", v)
	}
	http.Header(h).Add(strings.TrimSpace(k), strings.TrimSpace(val))
	return nil
}

// parse turns CLI arguments into a run config; asJSON selects output.
func parse(args []string) (cfg loadgen.Config, asJSON bool, err error) {
	fs := flag.NewFlagSet("loadgen", flag.ContinueOnError)
	header := headerFlags(http.Header{})
	var body, bodyFile string
	fs.StringVar(&cfg.URL, "url", "", "target URL (required)")
	fs.StringVar(&cfg.Method, "method", http.MethodPost, "HTTP method")
	fs.StringVar(&body, "body", "", "request body")
	fs.StringVar(&bodyFile, "body-file", "", "read request body from file")
	fs.Var(header, "H", "request header 'Name: value' (repeatable)")
	fs.IntVar(&cfg.Concurrency, "c", 1, "concurrent workers")
	fs.DurationVar(&cfg.Duration, "d", 10*time.Second, "run duration (ignored when -n is set)")
	fs.IntVar(&cfg.Requests, "n", 0, "total requests (overrides -d)")
	fs.IntVar(&cfg.Warmup, "warmup", 20, "unmeasured warm-up requests")
	fs.DurationVar(&cfg.Timeout, "timeout", 30*time.Second, "per-request timeout")
	fs.BoolVar(&asJSON, "json", false, "print the result as JSON")
	if err = fs.Parse(args); err != nil {
		return cfg, false, err
	}
	if cfg.Requests > 0 {
		cfg.Duration = 0
	}
	if bodyFile != "" {
		b, rerr := os.ReadFile(bodyFile)
		if rerr != nil {
			return cfg, false, rerr
		}
		body = string(b)
	}
	cfg.Body = []byte(body)
	cfg.Header = http.Header(header)
	if cfg.Header.Get("Content-Type") == "" && len(cfg.Body) > 0 {
		cfg.Header.Set("Content-Type", "application/json")
	}
	if cfg.URL == "" {
		return cfg, false, errors.New("-url is required")
	}
	return cfg, asJSON, nil
}

func run(ctx context.Context, args []string, out io.Writer) error {
	cfg, asJSON, err := parse(args)
	if err != nil {
		return err
	}
	res, err := loadgen.Run(ctx, cfg)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(res)
	}
	_, err = fmt.Fprint(out, res)
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "loadgen:", err)
		os.Exit(2)
	}
}
