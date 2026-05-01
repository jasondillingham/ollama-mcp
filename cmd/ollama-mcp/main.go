package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/jasondillingham/ollama-mcp/internal/config"
	"github.com/jasondillingham/ollama-mcp/internal/mcp"
)

var configPath = flag.String("config", "", "path to config file (default: ~/.config/ollama-mcp/config.yaml)")

func main() {
	flag.Parse()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	server := mcp.NewServer(cfg)

	// Error on shutdown is expected — MCP clients send SIGKILL without graceful shutdown.
	_ = server.Run(context.Background())
}
