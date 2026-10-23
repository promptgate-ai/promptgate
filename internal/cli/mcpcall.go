// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	mcpgateway "github.com/promptgate-ai/promptgate/internal/mcp/gateway"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

func newMCPCallCommand(app *App) *cobra.Command {
	var args string
	var asJSON bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "call <server__tool>",
		Short: "Call one tool the way an agent would, and print its result",
		Long: "call routes a tools/call through the MCP gateway in process: the\n" +
			"tool's name as agents see it, the server's tools filter, the same\n" +
			"translation for modern and legacy servers. Progress goes to stderr.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, a []string) error {
			snap, err := app.rebuild()
			if err != nil {
				return err
			}
			cfg := snap.Config.MCP
			server, _, ok := servers.Split(a[0], cfg.Separator)
			sc, found := cfg.Servers[server]
			arguments := jsontext.Value(args)
			if err := arguments.Compact(); err != nil || arguments.Kind() != '{' {
				return errors.New("--args must be a JSON object")
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			only := config.MCP{Separator: cfg.Separator, ListTTL: cfg.ListTTL, MaxResultBytes: cfg.MaxResultBytes}
			if ok && server == config.MCPEndpoints {
				// Endpoint tools run through a private gateway, like eval.
				g, err := app.startGateway(snap.Config, "")
				if err != nil {
					return err
				}
				defer g.stop()
				return app.callTool(ctx, snap, only, a[0], arguments, asJSON, localBridge{g, snap.Config.Surfaces.AIGateway.Mount})
			}
			switch {
			case !ok:
				return fmt.Errorf("%q is not <server>%s<tool> — see promptgate mcp tools", a[0], cfg.Separator)
			case !found:
				return fmt.Errorf("no MCP server %q in mcp.servers", server)
			case sc.Disabled:
				return fmt.Errorf("MCP server %q is disabled", server)
			}
			only.Servers = map[string]config.MCPServer{server: sc}
			return app.callTool(ctx, snap, only, a[0], arguments, asJSON, nil)
		},
	}
	cmd.Flags().StringVar(&args, "args", "{}", "the tool's arguments as a JSON object")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the whole result as JSON")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "how long the call may take")
	return cmd
}

// localBridge sends endpoint tool calls to the CLI's private gateway.
type localBridge struct {
	g     *localGateway
	mount string
}

func (b localBridge) Endpoint(_ context.Context, c mcpgateway.BridgeCall) (int, []byte, error) {
	res, err := b.g.post(b.mount+"/"+c.Slug, c.Body)
	return res.Status, []byte(res.Body), err
}

func (a *App) callTool(ctx context.Context, snap *snapshot.Snapshot, cfg config.MCP, name string, args jsontext.Value, asJSON bool,
	bridge mcpgateway.Bridge) error {
	pool := proxy.NewPool()
	defer pool.Close()
	set := servers.New(pool, nil)
	defer set.Close()
	extras, closeExtras := a.cliExtras(snap.Config)
	defer closeExtras()
	set.SetExtras(extras)
	set.Apply(cfg)
	gw := mcpgateway.New(mcpgateway.Options{Snapshot: func() *snapshot.Snapshot { return snap }, Servers: set,
		GuardLLM: guardLLM(pool), Bridge: bridge})
	params := map[string]any{"name": name, "arguments": args, "_meta": map[string]string{mcp.MetaProgressToken: "cli"}}
	m, err := mcp.NewRequest(mcp.IntID(1), mcp.MethodToolsCall, params)
	if err != nil {
		return err
	}
	resp := gw.Do(ctx, nil, m, func(n *mcp.Message) { a.progress(n) })
	if resp.Kind() == mcp.KindError {
		return fmt.Errorf("%s (code %d)", resp.Error.Message, resp.Error.Code)
	}
	var res struct {
		Content           []map[string]any `json:"content"`
		StructuredContent jsontext.Value   `json:"structuredContent"`
		IsError           bool             `json:"isError"`
	}
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return fmt.Errorf("tool result: %w", err)
	}
	if asJSON {
		v := resp.Result
		_ = v.Indent()
		fmt.Fprintln(a.Out, string(v))
	} else {
		printContent(a, res.Content, res.StructuredContent)
	}
	if res.IsError {
		return errors.New("the tool reported an error")
	}
	return nil
}

// progress prints a server's progress notification to stderr.
func (a *App) progress(n *mcp.Message) {
	if n.Method != mcp.MethodProgress {
		return
	}
	var p struct {
		Progress float64  `json:"progress"`
		Total    *float64 `json:"total"`
		Message  string   `json:"message"`
	}
	if json.Unmarshal(n.Params, &p) != nil {
		return
	}
	line := fmt.Sprintf("progress %g", p.Progress)
	if p.Total != nil {
		line += fmt.Sprintf("/%g", *p.Total)
	}
	if p.Message != "" {
		line += "  " + oneLine(p.Message)
	}
	fmt.Fprintln(a.Err, line)
}

// printContent prints text content as is and names everything else.
func printContent(a *App, content []map[string]any, structured jsontext.Value) {
	for _, c := range content {
		switch c["type"] {
		case "text":
			fmt.Fprintln(a.Out, c["text"])
		case "resource_link":
			fmt.Fprintf(a.Out, "[resource link %v]\n", c["uri"])
		case "resource":
			r, _ := c["resource"].(map[string]any)
			if text, ok := r["text"].(string); ok {
				fmt.Fprintln(a.Out, text)
			} else {
				fmt.Fprintf(a.Out, "[resource %v]\n", r["uri"])
			}
		default:
			fmt.Fprintf(a.Out, "[%v %v]\n", c["type"], c["mimeType"])
		}
	}
	if len(content) == 0 && len(structured) > 0 {
		_ = structured.Indent()
		fmt.Fprintln(a.Out, string(structured))
	}
}
