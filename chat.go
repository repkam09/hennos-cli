package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"
)

const maxAgentSteps = 25

// ToolDef describes a callable tool in OpenAI's function-calling schema.
type ToolDef struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

type FunctionDef struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	Parameters  map[string]interface{} `json:"parameters"`
}

// ToolCall is a model-requested invocation of a tool.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// Message is a single OpenAI chat message.
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// Tool pairs a wire-format definition with a local implementation.
type Tool struct {
	Def     ToolDef
	Execute func(ctx context.Context, argsJSON string) (string, error)
}

// toSDKMessages converts locally persisted messages into the SDK's
// chat message union types.
func toSDKMessages(messages []Message) []openai.ChatCompletionMessageParamUnion {
	out := make([]openai.ChatCompletionMessageParamUnion, 0, len(messages))
	for _, m := range messages {
		switch m.Role {
		case "system":
			out = append(out, openai.SystemMessage(m.Content))
		case "user":
			out = append(out, openai.UserMessage(m.Content))
		case "assistant":
			if len(m.ToolCalls) == 0 {
				out = append(out, openai.AssistantMessage(m.Content))
				continue
			}
			asst := openai.ChatCompletionAssistantMessageParam{}
			if m.Content != "" {
				asst.Content.OfString = openai.String(m.Content)
			}
			for _, tc := range m.ToolCalls {
				asst.ToolCalls = append(asst.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: tc.ID,
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name:      tc.Function.Name,
							Arguments: tc.Function.Arguments,
						},
					},
				})
			}
			out = append(out, openai.ChatCompletionMessageParamUnion{OfAssistant: &asst})
		case "tool":
			out = append(out, openai.ToolMessage(m.Content, m.ToolCallID))
		}
	}
	return out
}

func toSDKTools(tools []ToolDef) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, t := range tools {
		out = append(out, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        t.Function.Name,
			Description: openai.String(t.Function.Description),
			Parameters:  shared.FunctionParameters(t.Function.Parameters),
		}))
	}
	return out
}

// streamChat sends the conversation (and available tools) to the configured
// OpenAI-compatible API and streams the assistant's reply, invoking onDelta
// as text chunks arrive. It returns the full text content plus any tool
// calls the model requested.
func streamChat(ctx context.Context, cfg *Config, messages []Message, tools []ToolDef, onDelta func(string)) (string, []ToolCall, error) {
	opts := []option.RequestOption{
		option.WithBaseURL(strings.TrimRight(cfg.BaseURL, "/") + "/v1/"),
	}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	client := openai.NewClient(opts...)

	params := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(cfg.Model),
		Messages: toSDKMessages(messages),
	}
	if len(tools) > 0 {
		params.Tools = toSDKTools(tools)
	}

	stream := client.Chat.Completions.NewStreaming(ctx, params)
	defer stream.Close()

	var acc openai.ChatCompletionAccumulator
	var full strings.Builder
	for stream.Next() {
		chunk := stream.Current()
		acc.AddChunk(chunk)
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				full.WriteString(c.Delta.Content)
				onDelta(c.Delta.Content)
			}
		}
	}
	if err := stream.Err(); err != nil {
		var apiErr *openai.Error
		if errors.As(err, &apiErr) {
			if apiErr.StatusCode == http.StatusUnauthorized {
				return full.String(), nil, fmt.Errorf("unauthorized: invalid API key — set it via config, --key flag, or HENNOS_API_KEY env var")
			}
			if apiErr.Message != "" {
				return full.String(), nil, fmt.Errorf("server %d: %s", apiErr.StatusCode, apiErr.Message)
			}
			return full.String(), nil, fmt.Errorf("server %d: %s", apiErr.StatusCode, apiErr.Error())
		}
		return full.String(), nil, err
	}

	var calls []ToolCall
	if len(acc.Choices) > 0 {
		for _, tc := range acc.Choices[0].Message.ToolCalls {
			call := ToolCall{ID: tc.ID, Type: string(tc.Type)}
			if call.Type == "" {
				call.Type = "function"
			}
			call.Function.Name = tc.Function.Name
			call.Function.Arguments = tc.Function.Arguments
			calls = append(calls, call)
		}
	}
	return full.String(), calls, nil
}

// runAgent drives the tool-calling loop: it sends messages to the model,
// executes any requested tool calls, feeds the results back, and repeats
// until the model responds with plain text (or the step limit is hit).
// When quiet is true, colors and tool-call status lines are suppressed —
// only the model's answer text is printed.
func runAgent(ctx context.Context, cfg *Config, messages []Message, tools []Tool, quiet bool) ([]Message, error) {
	toolByName := make(map[string]Tool, len(tools))
	toolDefs := make([]ToolDef, len(tools))
	for i, t := range tools {
		toolByName[t.Def.Function.Name] = t
		toolDefs[i] = t.Def
	}

	for step := 0; step < maxAgentSteps; step++ {
		if !quiet {
			fmt.Print(colorCyan)
		}
		content, calls, err := streamChat(ctx, cfg, messages, toolDefs, func(delta string) {
			fmt.Print(delta)
		})
		if !quiet {
			fmt.Print(colorReset)
		}
		if err != nil {
			return messages, err
		}

		if len(calls) == 0 {
			if content != "" {
				if !quiet {
					fmt.Println()
				}
				messages = append(messages, Message{Role: "assistant", Content: content})
			}
			return messages, nil
		}

		if content != "" && !quiet {
			fmt.Println()
		}
		messages = append(messages, Message{Role: "assistant", Content: content, ToolCalls: calls})

		for _, call := range calls {
			result := executeToolCall(ctx, call, toolByName, quiet)
			messages = append(messages, Message{Role: "tool", ToolCallID: call.ID, Content: result})
		}
	}
	return messages, fmt.Errorf("stopped after %d tool-call rounds without a final answer", maxAgentSteps)
}

func executeToolCall(ctx context.Context, call ToolCall, tools map[string]Tool, quiet bool) string {
	if !quiet {
		fmt.Printf("%s[tool] %s%s\n", colorYellow, call.Function.Name, colorReset)
	}

	tool, ok := tools[call.Function.Name]
	if !ok {
		msg := fmt.Sprintf("unknown tool %q", call.Function.Name)
		if !quiet {
			fmt.Printf("%s  error: %s%s\n", colorYellow, msg, colorReset)
		}
		return "error: " + msg
	}

	result, err := tool.Execute(ctx, call.Function.Arguments)
	if err != nil {
		if !quiet {
			fmt.Printf("%s  error: %v%s\n", colorYellow, err, colorReset)
		}
		return "error: " + err.Error()
	}
	if !quiet {
		fmt.Printf("%s  ok%s\n", colorYellow, colorReset)
	}
	return result
}
