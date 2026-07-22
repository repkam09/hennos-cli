package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const braveSearchURL = "https://api.search.brave.com/res/v1/web/search"

// webSearchTools returns the web_search tool backed by the Brave Search
// API, or nil if no API key is configured — in which case the agent has no
// tools available at all.
func webSearchTools(apiKey string) []Tool {
	if apiKey == "" {
		return nil
	}
	return []Tool{
		{
			Def: ToolDef{Type: "function", Function: FunctionDef{
				Name:        "web_search",
				Description: "Search the web using the Brave Search API and return matching results (title, URL, and snippet).",
				Parameters: map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"query": map[string]interface{}{"type": "string", "description": "The search query."},
						"count": map[string]interface{}{"type": "integer", "description": "Number of results to return (default 5, max 20)."},
					},
					"required": []string{"query"},
				},
			}},
			Execute: func(ctx context.Context, argsJSON string) (string, error) {
				var args struct {
					Query string `json:"query"`
					Count int    `json:"count"`
				}
				if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
					return "", fmt.Errorf("invalid arguments: %w", err)
				}
				if strings.TrimSpace(args.Query) == "" {
					return "", fmt.Errorf("query is required")
				}
				count := args.Count
				if count <= 0 {
					count = 5
				}
				if count > 20 {
					count = 20
				}
				return braveWebSearch(ctx, apiKey, args.Query, count)
			},
		},
	}
}

func braveWebSearch(ctx context.Context, apiKey, query string, count int) (string, error) {
	u := braveSearchURL + "?q=" + url.QueryEscape(query) + "&count=" + strconv.Itoa(count)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", apiKey)

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("brave search api %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Web.Results) == 0 {
		return "(no results)", nil
	}

	var sb strings.Builder
	for i, r := range parsed.Web.Results {
		fmt.Fprintf(&sb, "%d. %s\n   %s\n   %s\n\n", i+1, r.Title, r.URL, r.Description)
	}
	return sb.String(), nil
}
