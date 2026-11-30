// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

// navSection groups sidebar links under a label.
type navSection struct {
	Label string
	Items []navItem
}

// navItem is one sidebar link; Key matches page.Active.
type navItem struct {
	Key, Label, Icon, Path string
}

// nav is the sidebar. Pages join it as they are built.
var nav = []navSection{
	{Items: []navItem{{Key: "dashboard", Label: "Dashboard", Icon: "dashboard", Path: "/"}}},
	{Label: "AI Gateway", Items: []navItem{
		{Key: "endpoints", Label: "Endpoints", Icon: "endpoints", Path: "/endpoints"},
		{Key: "playground", Label: "Playground", Icon: "playground", Path: "/playground"},
	}},
	{Label: "MCP Gateway", Items: []navItem{
		{Key: "mcp", Label: "MCP servers", Icon: "packages", Path: "/mcp"},
	}},
	{Label: "API Gateway", Items: []navItem{
		{Key: "apis", Label: "APIs", Icon: "providers", Path: "/apis"},
		{Key: "connections", Label: "Connections", Icon: "creds", Path: "/connections"},
	}},
	{Label: "Observability", Items: []navItem{
		{Key: "logs", Label: "Logs", Icon: "logs", Path: "/logs"},
		{Key: "cost", Label: "Cost", Icon: "cost", Path: "/cost"},
		{Key: "webhooks", Label: "Webhooks", Icon: "bell", Path: "/webhooks"},
	}},
	{Label: "Security", Items: []navItem{
		{Key: "keys", Label: "Keys", Icon: "tokens", Path: "/keys"},
		{Key: "guardrails", Label: "Guardrails", Icon: "shield", Path: "/policies/guardrails"},
		{Key: "limits", Label: "Rate limits", Icon: "metrics", Path: "/policies/limits"},
		{Key: "budgets", Label: "Budgets", Icon: "cost", Path: "/policies/budgets"},
	}},
	{Label: "Settings", Items: []navItem{
		{Key: "providers", Label: "Providers & models", Icon: "providers", Path: "/policies/providers"},
		{Key: "pricing", Label: "Prices", Icon: "cost", Path: "/settings/pricing"},
		{Key: "config", Label: "Config file", Icon: "file", Path: "/config"},
		{Key: "audit", Label: "Audit trail", Icon: "audit", Path: "/settings/audit"},
		{Key: "settings", Label: "Settings", Icon: "settings", Path: "/settings"},
	}},
}
