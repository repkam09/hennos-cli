package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"
)

const defaultBaseURL = "https://bot.hennos.app"

const (
	colorGreen  = "\033[32m"
	colorCyan   = "\033[36m"
	colorYellow = "\033[33m"
	colorReset  = "\033[0m"
)

type Config struct {
	SessionID string `json:"sessionId"`
	Author    string `json:"author"`
	BaseURL   string `json:"baseUrl"`
}

type sseEvent struct {
	Event    string       `json:"event,omitempty"`
	Role     string       `json:"role,omitempty"`
	Content  string       `json:"content,omitempty"`
	Artifact *sseArtifact `json:"artifact,omitempty"`
	Status   *sseStatus   `json:"status,omitempty"`
}

type sseArtifact struct {
	FilePath    string `json:"filePath"`
	MimeType    string `json:"mime_type"`
	Description string `json:"description,omitempty"`
}

type sseStatus struct {
	Type    string      `json:"type"`
	Payload interface{} `json:"payload,omitempty"`
}

type historyMessage struct {
	Content string `json:"content"`
	Role    string `json:"role"`
	User    string `json:"user"`
	Date    string `json:"date"`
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

func configPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(home, ".config", "hennos-cli", "config.json")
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

// readSSE connects to the SSE stream and forwards events to ch until the
// connection closes or ctx is cancelled.
func readSSE(ctx context.Context, baseURL, sessionID string, ch chan<- sseEvent) error {
	url := fmt.Sprintf("%s/hennos/conversation/%s/stream", baseURL, sessionID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event sseEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
			continue
		}
		select {
		case ch <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return scanner.Err()
}

// startSSE runs readSSE in a goroutine and reconnects on failure.
func startSSE(ctx context.Context, baseURL, sessionID string, ch chan<- sseEvent) {
	go func() {
		for {
			err := readSSE(ctx, baseURL, sessionID, ch)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				log.Printf("SSE error: %v — reconnecting in 5s", err)
			}
			select {
			case <-time.After(5 * time.Second):
			case <-ctx.Done():
				return
			}
		}
	}()
}

func postMessage(baseURL, sessionID, author, message string) error {
	url := fmt.Sprintf("%s/hennos/conversation/%s/message", baseURL, sessionID)
	body, _ := json.Marshal(map[string]string{"message": message, "author": author})
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

func fetchHistory(baseURL, sessionID string) ([]historyMessage, error) {
	url := fmt.Sprintf("%s/hennos/conversation/%s", baseURL, sessionID)
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server %d", resp.StatusCode)
	}
	var msgs []historyMessage
	if err := json.NewDecoder(resp.Body).Decode(&msgs); err != nil {
		return nil, err
	}
	return msgs, nil
}

func printHistory(msgs []historyMessage, count int) {
	start := len(msgs) - count
	if start < 0 {
		start = 0
	}
	if start >= len(msgs) {
		return
	}
	fmt.Println("--- Recent history ---")
	for _, m := range msgs[start:] {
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

func deleteSession(baseURL, sessionID string) {
	url := fmt.Sprintf("%s/hennos/conversation/%s", baseURL, sessionID)
	req, err := http.NewRequest(http.MethodDelete, url, nil)
	if err != nil {
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

func main() {
	urlFlag := flag.String("url", "", "Hennos base URL (default: "+defaultBaseURL+")")
	authorFlag := flag.String("author", "", "Your display name (default: current OS username)")
	flag.Parse()

	cfg := loadConfig()

	if *urlFlag != "" {
		cfg.BaseURL = *urlFlag
	}
	if *authorFlag != "" {
		cfg.Author = *authorFlag
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}
	if cfg.Author == "" {
		cfg.Author = osUsername()
	}
	if cfg.SessionID == "" {
		cfg.SessionID = newUUID()
	}
	saveConfig(cfg)

	var (
		sseCancel context.CancelFunc
		msgChan   chan sseEvent
	)

	startSession := func() {
		msgChan = make(chan sseEvent, 16)
		var ctx context.Context
		ctx, sseCancel = context.WithCancel(context.Background())
		startSSE(ctx, cfg.BaseURL, cfg.SessionID, msgChan)
	}
	startSession()

	if history, err := fetchHistory(cfg.BaseURL, cfg.SessionID); err == nil && len(history) > 0 {
		printHistory(history, 4)
	}

	scanner := bufio.NewScanner(os.Stdin)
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
				sseCancel()
				fmt.Println("Goodbye!")
				return
			case "/reset":
				fmt.Print("Resetting session...")
				deleteSession(cfg.BaseURL, cfg.SessionID)
				sseCancel()
				cfg.SessionID = newUUID()
				saveConfig(cfg)
				startSession()
				fmt.Printf(" done.\nNew session: %s\n\n", cfg.SessionID)
			case "/session":
				fmt.Printf("Session: %s\n", cfg.SessionID)
			case "/help":
				fmt.Println("  /reset    start a new conversation")
				fmt.Println("  /session  print the current session ID")
				fmt.Println("  /quit     exit")
			default:
				fmt.Printf("Unknown command %q — type /help for a list.\n", parts[0])
			}
			continue
		}

		if err := postMessage(cfg.BaseURL, cfg.SessionID, cfg.Author, input); err != nil {
			fmt.Printf("Error: %v\n", err)
			continue
		}

		fmt.Println()
	waitLoop:
		for {
			select {
			case event := <-msgChan:
				if event.Artifact != nil {
					localName := filepath.Base(event.Artifact.FilePath)

					desc := event.Artifact.Description
					if desc == "" {
						desc = event.Artifact.MimeType
					}
					fmt.Printf("%s[artifact saved: %s — %s]%s\n", colorYellow, localName, desc, colorReset)
					continue
				}
				if event.Status != nil {
					fmt.Printf("%s[%s]%s\n", colorYellow, event.Status.Type, colorReset)
					continue
				}
				if event.Role == "assistant" && event.Content != "" {
					fmt.Printf("%s%s%s\n\n", colorCyan, event.Content, colorReset)
					break waitLoop
				}
			case <-time.After(90 * time.Second):
				fmt.Println("[No response — the server may be busy.]")
				break waitLoop
			}
		}
	}

	sseCancel()
}
