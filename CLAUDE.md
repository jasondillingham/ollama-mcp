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

## Pre-public checklist

The repo is currently **private** at `github.com/jasondillingham/ollama-mcp`. Before flipping it public:

### Required

- [ ] **Verify defaults are LAN-neutral.** The example `config.yaml` should not reference any of your private IPs. Default to `localhost`. The README and example files should never name internal hostnames.
- [ ] **Test the install flow on a fresh clone.** `git clone` to /tmp, `make build`, point a Claude config at it, exercise each tool against a real Ollama instance.
- [ ] **Pick safe default model names.** The example config currently lists `llama3.1:8b`, `llama3.2-vision:11b`, `mxbai-embed-large` — these are all open-weight, easy-to-pull defaults. Don't ship with `gemma4:26b` defaults — that's a 16GB pull.
- [ ] **Confirm the LICENSE is correct** (MIT, copyright 2026 Jason Dillingham).
- [ ] **Re-read README.** Especially the "Security notes" section — make sure the framing is honest about what protections exist (none, beyond the schema gates) and what doesn't (no auth on Ollama itself).

### Strongly recommended

- [ ] **Add a `.github/workflows/build.yml`** GitHub Action — `go build ./...` on push.
- [ ] **Sample blueprints not applicable here.** But consider an asciinema cast of "list_models on a multi-host setup" — shows the multi-host story.
- [ ] **Add tests for the Ollama client** — at minimum, table-driven tests against a mocked HTTP server. The tool handlers are thin enough to skip, but the client deserves coverage.
- [ ] **Document `pull_model` timeout behavior.** Current default `http.Client.Timeout` is 30 minutes. That's enough for most pulls, but a 70B model on a slow connection could exceed it. Mention this in the README.

### Nice to have

- [ ] **Streaming generate**. Currently `generate` and `vision` buffer the entire response before returning. Streaming over MCP is more involved (server-sent events via the SDK) but better UX for long completions. Probably v0.2.
- [ ] **A `chat` tool** that wraps `/api/chat` with a multi-turn message array. Right now you can simulate it with `generate` + concatenation, but a proper tool is cleaner.
- [ ] **A `swap` convenience tool** that combines `unload_model` (current model) + a primer call to load a new one. Single round-trip from Claude's perspective.
- [ ] **Per-host `default_text_model` overrides.** Useful when one host has small models and another has big ones.

### Flip-it-public command

```bash
gh repo edit jasondillingham/ollama-mcp --visibility public --accept-visibility-change-consequences
git tag v0.1.0
git push --tags
gh release create v0.1.0 --generate-notes
```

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
