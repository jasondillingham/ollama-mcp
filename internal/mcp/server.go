package mcp

import (
	"context"

	"github.com/jasondillingham/ollama-mcp/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Server struct {
	mcpServer  *mcp.Server
	config     *config.Config
	modelCache *modelCache
}

func NewServer(cfg *config.Config) *Server {
	s := &Server{config: cfg, modelCache: newModelCache()}
	s.mcpServer = mcp.NewServer(
		&mcp.Implementation{
			Name:    "ollama-mcp",
			Version: "0.1.0",
		},
		nil,
	)
	s.registerTools()
	return s
}

func (s *Server) Run(ctx context.Context) error {
	transport := &mcp.StdioTransport{}
	return s.mcpServer.Run(ctx, transport)
}

func (s *Server) registerTools() {
	// Model management
	s.registerListModels()
	s.registerRunningModels()
	s.registerModelInfo()
	s.registerModelDiskUsage()
	s.registerPullModel()
	s.registerUnloadModel()
	s.registerSwapModel()
	s.registerCopyModel()
	s.registerDeleteModel()
	// Inference
	s.registerGenerate()
	s.registerChat()
	s.registerVision()
	s.registerEmbed()
	s.registerBenchmark()
	s.registerCompareModels()
	// Meta
	s.registerHosts()
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
	}
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
}
