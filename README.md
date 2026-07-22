# hennos-cli

A lightweight command-line interface for intereacting with the Hennos AI Agent.

## Features

- **Interactive terminal chat** — Send messages and stream AI responses in real time
- **Non-interactive mode** — Run a single prompt with `-p`/`--prompt` (or a positional argument) and get a plain-text answer back, suitable for scripting
- **Web search** — If a Brave Search API key is configured, the model can call a `web_search` tool to look things up. With no key configured, the agent has no tool access at all
- **Persistent local sessions** — Conversation history is stored locally and resumes across restarts (interactive mode only)
- **Lightweight** — Pure Go, no external dependencies

## Installation

### From source

```bash
go build -o hennos-cli .
```

### Using the install script

```bash
chmod +x install.sh
./install.sh
```

## Usage

```bash
# Start an interactive chat session
hennos-cli

# Run a single prompt non-interactively and print the response
hennos-cli "what's the capital of France?"
hennos-cli -p "what's the capital of France?"

# Set your display name (optional)
hennos-cli --author YourName
```

## Non-interactive mode

Passing a prompt as a positional argument, or via `-p`/`--prompt`, runs the
agent once and exits — no prompt loop, no colors or `[tool]` status lines,
and no session history is read or written. This is intended for scripting
and piping output to other tools:

```bash
hennos-cli "summarize the latest go release notes" > summary.txt
```

## Commands

Type these commands in the chat to control the session (interactive mode only):

| Command            | Description                               |
| ------------------ | ----------------------------------------- |
| `/reset`           | Start a new conversation (clears history) |
| `/session`         | Display the current session ID            |
| `/tools`           | List available tools                      |
| `/quit` or `/exit` | Exit the program                          |
| `/help`            | Show available commands                   |

## Tools

The agent has no filesystem or shell access. The only tool it can call is
`web_search`, which is only available when a Brave Search API key is
configured — otherwise the agent has no tools at all.

| Tool         | Description                                                                                                       | Requires                                 |
| ------------ | ----------------------------------------------------------------------------------------------------------------- | ---------------------------------------- |
| `web_search` | Search the web via the [Brave Search API](https://brave.com/search/api/) and return matching titles/URLs/snippets | `braveApiKey` in config or `--brave-key` |

## Configuration

The client stores configuration in `~/.config/hennos-cli/config.json`:

```json
{
  "sessionId": "auto-generated",
  "author": "YourName",
  "baseUrl": "https://api.hennos.app",
  "apiKey": "your-api-key",
  "model": "hennos",
  "braveApiKey": "your-brave-search-api-key"
}
```

Conversation history is stored per session in
`~/.config/hennos-cli/history/<sessionId>.json` and reloaded automatically on
the next run. Use `/reset` to start a fresh session. History is only used in
interactive mode.

## API Key

The API key is resolved in this order: `--key` flag, `apiKey` in config, then
the `HENNOS_API_KEY` environment variable.

```bash
hennos-cli --key your-api-key
```

## Brave Search API Key

The `web_search` tool is enabled only when a Brave Search API key is
available, resolved in this order: `--brave-key` flag, then `braveApiKey` in
config.

```bash
hennos-cli --brave-key your-brave-api-key
```

## Building

```bash
go build -o hennos-cli .
```

## License

MIT
