# ollama-mcp

[![build](https://github.com/jasondillingham/ollama-mcp/actions/workflows/build.yml/badge.svg)](https://github.com/jasondillingham/ollama-mcp/actions/workflows/build.yml)

An MCP server that lets Claude (or any MCP-compatible client) manage and call your local [Ollama](https://ollama.com/) hosts.

Multi-host aware. Read what's installed. See what's loaded in VRAM. Pull, unload, delete. Run text generation, vision generation, or embeddings — all without leaving the conversation.

## Why

If you run Ollama on more than one machine — a desktop, a homelab GPU box, a beefy workstation — the friction of "ssh in to check what's loaded, swap a model, run a quick test prompt" adds up fast. This MCP server collapses all of that into tools an LLM can call directly.

It also subsumes the common pattern of "I have a vision-capable model and I want to ask it a question about an image." No more shelling out to curl with base64-encoded payloads.

## Tools

**Model management**

| Tool | What it does |
|---|---|
| `list_models` | List models installed on a host |
| `running_models` | List models currently loaded in VRAM (with size + expires_at) |
| `model_info` | Detailed metadata for one model: parameters, template, system, family. License text is omitted by default — pass `include_license=true` to include it (Ollama duplicates the license into both the `license` field and the modelfile, so omitting saves ~20KB of noise per call). |
| `pull_model` | Download a model onto a host (long-running) |
| `unload_model` | Evict a model from VRAM without deleting. Reports whether the model was actually loaded — calling on a cold model returns "was not loaded" rather than false success. |
| `swap` | Convenience: evict `from` and warm-load `to` in one call. Pre-checks `to` is installed. |
| `copy_model` | Duplicate a model under a new name on the same host. Useful for spinning up prompt-tuned variants without touching the original. |
| `delete_model` | Permanently delete a model from disk (requires `confirm: true`) |

**Inference**

| Tool | What it does |
|---|---|
| `generate` | One-shot text completion. Pre-checks the requested model is installed (fail-fast with a `pull_model` hint if not). |
| `chat` | Multi-turn conversation. Pass an array of role/content messages; returns the assistant's next reply. Use this when you have prior turns or need explicit role separation. |
| `vision` | Multimodal: image + prompt → text. Reads `image_path` (capped at 20MB) or accepts pre-encoded `image_base64`. |
| `embed` | Vector embedding for a piece of text |

**Meta**

| Tool | What it does |
|---|---|
| `hosts` | List configured Ollama hosts |

Every tool except `hosts` accepts an optional `host` argument. Omit it and the host marked `default: true` in your config is used.

A 30-second per-host model availability cache backs `generate`, `chat`, `vision`, `embed`, and `swap` — when a requested model isn't installed, you get an instant local error with a `pull_model` hint instead of a delayed HTTP 404 from Ollama.

## Install

Requires Go 1.26+ and a running Ollama instance somewhere reachable.

```bash
git clone https://github.com/jasondillingham/ollama-mcp
cd ollama-mcp
make build
# binary at bin/ollama-mcp
```

## Configure

Drop `examples/config.yaml` at `~/.config/ollama-mcp/config.yaml` and adjust:

```yaml
hosts:
  local:
    url: http://localhost:11434
    default: true
  gpu-rig:
    url: http://10.0.0.20:11434

default_text_model: llama3.1:8b
default_vision_model: llama3.2-vision:11b
default_embed_model: mxbai-embed-large
```

Environment overrides (handy for one-off testing):
- `OLLAMA_MCP_DEFAULT_TEXT_MODEL`
- `OLLAMA_MCP_DEFAULT_VISION_MODEL`
- `OLLAMA_MCP_DEFAULT_EMBED_MODEL`

## Wire into Claude Desktop / Claude Code

```json
{
  "mcpServers": {
    "ollama": {
      "command": "/absolute/path/to/ollama-mcp/bin/ollama-mcp"
    }
  }
}
```

See `examples/claude-desktop-config.json`.

## Example prompts

> Claude, what's loaded on my gpu-rig right now?

→ calls `running_models host=gpu-rig`

> Pull qwen2.5-coder:14b onto my workstation. Heads up, this'll take a few minutes.

→ calls `pull_model host=workstation model=qwen2.5-coder:14b`

> Swap from gemma4:26b to llama3.1:70b on the gpu-rig.

→ calls `swap host=gpu-rig from=gemma4:26b to=llama3.1:70b` — collapses unload + warm-load into one round-trip.

> Have a quick chat with llama3.1:8b — explain the diff between buffered and unbuffered channels, then I'll ask a follow-up.

→ calls `chat` with the running message history, lets the model see prior turns.

> Look at /Users/me/screenshots/site.png and tell me what's wrong with the typography.

→ calls `vision image_path=/Users/me/screenshots/site.png prompt="..."`

> Make me a tuned copy of gemma4:26b for the architect prompt, called gemma4:26b-architect.

→ calls `copy_model source=gemma4:26b destination=gemma4:26b-architect`. Modify the copy's system prompt via Modelfile after.

## Security notes

- The MCP server makes outbound HTTP calls only — to Ollama hosts you've configured. It opens no listener of its own.
- `delete_model` is gated by `confirm: true`. The schema makes Claude pass it explicitly.
- No authentication on Ollama itself — if your Ollama hosts are reachable on the LAN, anyone on the LAN can hit them. That's an Ollama config concern, not an MCP one. Bind Ollama to `127.0.0.1` or use a firewall if you care.

## License

MIT — see `LICENSE`.
