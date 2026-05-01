BINARY := ollama-mcp
BUILD_DIR := bin

.PHONY: build run clean tidy test

build:
	go build -o $(BUILD_DIR)/$(BINARY) ./cmd/ollama-mcp/

run: build
	$(BUILD_DIR)/$(BINARY)

tidy:
	go mod tidy

test:
	go test ./...

clean:
	rm -rf $(BUILD_DIR)
