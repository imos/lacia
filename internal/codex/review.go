package codex

import (
	"context"
	"encoding/json"
	"fmt"
)

func disabledMCP(ctx context.Context, c *client, workspace string) (map[string]any, error) {
	var settings struct {
		Config struct {
			MCP map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	if err := c.call(ctx, "config/read", map[string]string{"cwd": workspace}, &settings); err != nil {
		return nil, err
	}
	servers := make(map[string]any, len(settings.Config.MCP))
	for name := range settings.Config.MCP {
		servers[name] = map[string]bool{"enabled": false}
	}
	return servers, nil
}

func checkReviewMCP(ctx context.Context, c *client, threadID string) error {
	cursor := ""
	for {
		var page struct {
			Data []struct {
				Name   string `json:"name"`
				Status string `json:"runtimeStatus"`
			} `json:"data"`
			Next string `json:"nextCursor"`
		}
		params := map[string]string{"threadId": threadID, "detail": "toolsAndAuthOnly"}
		if cursor != "" {
			params["cursor"] = cursor
		}
		if err := c.call(ctx, "mcpServerStatus/list", params, &page); err != nil {
			return err
		}
		for _, server := range page.Data {
			if server.Status != "disabled" {
				return fmt.Errorf("Discordの投稿を読む会話で、外部の道具%sを止められませんでした", server.Name)
			}
		}
		if cursor = page.Next; cursor == "" {
			return nil
		}
	}
}
