# CLAUDE.md

Guidance for Claude Code when working in this repository.

## What this is

`ollama-mcp` is a Go MCP server that exposes a local (or LAN-reachable) Ollama instance as a set of MCP tools. Lets an LLM list models, see what's loaded in VRAM, pull/unload/delete models, and run text/vision/embedding generation — all over JSON-RPC stdio.

## Build & Run

```bash
make build          # compiles to bin/ollama-mcp
make run            # build + run as MCP stdio server
make tidy           # go mod tidy
make clean          # rm -rf bin/
```

Speaks JSON-RPC on stdin/stdout. No HTTP listener.

## Architecture

- **cmd/ollama-mcp/main.go** — entry point. Loads config, creates server, runs stdio transport.
- **internal/ollama/** — HTTP client + types for Ollama's REST API (`/api/tags`, `/api/ps`, `/api/show`, `/api/pull`, `/api/delete`, `/api/generate`, `/api/embeddings`). All tool handlers use this client.
- **internal/config/** — multi-host YAML config + env overrides.
- **internal/mcp/** — server scaffolding, helpers, and tool registrations split across:
  - `model_tools.go` — list, running, info, pull, unload, delete
  - `inference_tools.go` — generate, vision, embed
  - `meta_tools.go` — hosts

## Stdout discipline

Stdout is reserved for MCP JSON-RPC. **Never** write logs or debug prints to stdout. All logging goes to stderr.

## Status

Public at `github.com/jasondillingham/ollama-mcp`.

## Security model

This server makes outbound HTTP calls only. It does **not** expose any inbound listener — MCP runs over stdio so the only "client" is the local LLM that spawned it.

Two security concerns to be honest about:

1. **No auth on Ollama itself.** If your Ollama host listens on a non-loopback interface, anyone on that network can hit it. This is an Ollama deployment concern, not an MCP one. Bind to 127.0.0.1 or use a firewall.

2. **`vision` reads files from the server's filesystem.** `image_path` is unconstrained — if Claude is told to call `vision image_path=/etc/shadow`, the server will try to read it. Currently mitigated by: (a) Claude isn't likely to ask, (b) reading random binary files just produces garbage to the vision model. If this becomes an issue, add a path allowlist to config.

## Future work (not blocking public release)

- Streaming responses via MCP SSE.
- Per-host model defaults.
- A `swap` tool (unload + load primer in one call).
- A `chat` tool wrapping `/api/chat`.
- Automatic vision-model detection (some models are vision, some aren't — could cache per-host).
