package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.hennos.app"
	defaultModel   = "hennos"
	requestTimeout = 240 * time.Second
)

const (
	colorGreen  = "\033[32m"
	colorCyan   = "\033[36m"
	colorYellow = "\033[33m"
	colorReset  = "\033[0m"
)

type Config struct {
	SessionID   string `json:"sessionId"`
	Author      string `json:"author"`
	BaseURL     string `json:"baseUrl"`
	APIKey      string `json:"apiKey,omitempty"`
	Model       string `json:"model"`
	BraveAPIKey string `json:"braveApiKey,omitempty"`
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func osUsername() string {
	u, err := user.Current()
	if err != nil {
		return "User"
	}
	return u.Username
}

func configDir() string {
	if exe, err := os.Executable(); err == nil {
		local := filepath.Join(filepath.Dir(exe), "config.json")
		if _, err := os.Stat(local); err == nil {
			return filepath.Dir(exe)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".config", "hennos-cli")
}

func configPath() string {
	return filepath.Join(configDir(), "config.json")
}

func historyPath(sessionID string) string {
	return filepath.Join(configDir(), "history", sessionID+".json")
}

func loadConfig() *Config {
	data, err := os.ReadFile(configPath())
	if err != nil {
		return &Config{}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return &Config{}
	}
	return &cfg
}

func saveConfig(cfg *Config) {
	p := configPath()
	os.MkdirAll(filepath.Dir(p), 0755)
	data, _ := json.MarshalIndent(cfg, "", "  ")
	os.WriteFile(p, data, 0644)
}

func loadHistory(sessionID string) []Message {
	data, err := os.ReadFile(historyPath(sessionID))
	if err != nil {
		return nil
	}
	var msgs []Message
	if err := json.Unmarshal(data, &msgs); err != nil {
		return nil
	}
	return msgs
}

func saveHistory(sessionID string, msgs []Message) {
	p := historyPath(sessionID)
	os.MkdirAll(filepath.Dir(p), 0755)
	data, _ := json.MarshalIndent(msgs, "", "  ")
	os.WriteFile(p, data, 0644)
}

func deleteHistory(sessionID string) {
	os.Remove(historyPath(sessionID))
}

func printHistory(msgs []Message, count int) {
	var chat []Message
	for _, m := range msgs {
		if (m.Role == "user" || m.Role == "assistant") && m.Content != "" {
			chat = append(chat, m)
		}
	}
	start := len(chat) - count
	if start < 0 {
		start = 0
	}
	if start >= len(chat) {
		return
	}
	fmt.Println("--- Recent history ---")
	for _, m := range chat[start:] {
		if m.Role == "user" {
			fmt.Printf("%s> %s%s\n", colorGreen, m.Content, colorReset)
		} else {
			fmt.Printf("%s%s%s\n", colorCyan, m.Content, colorReset)
		}
		fmt.Println()
	}
	fmt.Println("----------------------")
	fmt.Println()
}

func systemPrompt(cfg *Config, cwd string) Message {
	toolsLine := "You do not have any tools available right now, so answer from your own knowledge."
	if cfg.BraveAPIKey != "" {
		toolsLine = "You have a web_search tool available (backed by Brave Search). Use it when a question needs " +
			"current or external information, and prefer the smallest number of searches that answers the question."
	}
	return Message{Role: "system", Content: fmt.Sprintf(
		"You are a helpful AI assistant running as a local command-line agent. "+
			"The user's name is %s. The current working directory is %s. "+
			"%s Always reply with a direct, plain-text answer for the user — never output your internal "+
			"reasoning or a raw JSON object as your final response.",
		cfg.Author, cwd, toolsLine,
	)}
}

func main() {
	urlFlag := flag.String("url", "", "Hennos API URL (default: "+defaultBaseURL+")")
	authorFlag := flag.String("author", "", "Your display name (default: current OS username)")
	keyFlag := flag.String("key", "", "API key (Bearer token)")
	modelFlag := flag.String("model", "", "Model name (default: "+defaultModel+")")
	braveKeyFlag := flag.String("brave-key", "", "Brave Search API key, enables the web_search tool")
	promptFlag := flag.String("p", "", "Run a single prompt in non-interactive mode and print the response")
	promptLongFlag := flag.String("prompt", "", "Alias for -p")
	flag.Parse()

	prompt := *promptFlag
	if prompt == "" {
		prompt = *promptLongFlag
	}
	if prompt == "" && flag.NArg() > 0 {
		prompt = strings.Join(flag.Args(), " ")
	}

	cfg := loadConfig()

	if *urlFlag != "" {
		cfg.BaseURL = *urlFlag
	}
	if *authorFlag != "" {
		cfg.Author = *authorFlag
	}
	if *keyFlag != "" {
		cfg.APIKey = *keyFlag
	}
	if *modelFlag != "" {
		cfg.Model = *modelFlag
	}
	if *braveKeyFlag != "" {
		cfg.BraveAPIKey = *braveKeyFlag
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}
	if cfg.Author == "" {
		cfg.Author = osUsername()
	}
	if cfg.Model == "" {
		cfg.Model = defaultModel
	}
	if cfg.APIKey == "" {
		cfg.APIKey = os.Getenv("HENNOS_API_KEY")
	}
	if cfg.SessionID == "" {
		cfg.SessionID = newUUID()
	}
	saveConfig(cfg)

	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}

	tools := webSearchTools(cfg.BraveAPIKey)

	if prompt != "" {
		runOnce(cfg, cwd, prompt, tools)
		return
	}

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	messages := loadHistory(cfg.SessionID)
	if len(messages) == 0 {
		messages = []Message{systemPrompt(cfg, cwd)}
	} else {
		printHistory(messages, 8)
	}

	for {
		fmt.Print(colorGreen + "> " + colorReset)
		if !scanner.Scan() {
			break
		}
		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}

		if strings.HasPrefix(input, "/") {
			parts := strings.Fields(input)
			switch strings.ToLower(parts[0]) {
			case "/quit", "/exit":
				fmt.Println("Goodbye!")
				return
			case "/reset":
				deleteHistory(cfg.SessionID)
				cfg.SessionID = newUUID()
				saveConfig(cfg)
				messages = []Message{systemPrompt(cfg, cwd)}
				fmt.Printf("Started new session: %s\n\n", cfg.SessionID)
			case "/session":
				fmt.Printf("Session: %s\n", cfg.SessionID)
			case "/model":
				fmt.Printf("Model: %s (%s)\n", cfg.Model, cfg.BaseURL)
			case "/tools":
				if len(tools) == 0 {
					fmt.Println("No tools available — set a Brave Search API key (--brave-key or braveApiKey in config.json) to enable web_search.")
				} else {
					fmt.Println("Available tools:")
					for _, t := range tools {
						fmt.Printf("  %s — %s\n", t.Def.Function.Name, t.Def.Function.Description)
					}
				}
			case "/help":
				fmt.Println("  /reset    start a new conversation")
				fmt.Println("  /session  print the current session ID")
				fmt.Println("  /model    print the current model and API base URL")
				fmt.Println("  /tools    list available tools")
				fmt.Println("  /quit     exit")
			default:
				fmt.Printf("Unknown command %q — type /help for a list.\n", parts[0])
			}
			continue
		}

		messages = append(messages, Message{Role: "user", Content: input})

		fmt.Println()
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		result, err := runAgent(ctx, cfg, messages, tools, false)
		cancel()
		fmt.Println()

		if err != nil {
			messages = messages[:len(messages)-1]
			fmt.Printf("%sError: %v%s\n\n", colorYellow, err, colorReset)
			continue
		}

		messages = result
		saveHistory(cfg.SessionID, messages)
	}
}

// runOnce handles non-interactive invocation (-p/--prompt or a positional
// argument): it sends a single prompt, prints the plain-text response, and
// exits without touching session history.
func runOnce(cfg *Config, cwd, prompt string, tools []Tool) {
	messages := []Message{systemPrompt(cfg, cwd), {Role: "user", Content: prompt}}

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	_, err := runAgent(ctx, cfg, messages, tools, true)
	fmt.Println()

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
