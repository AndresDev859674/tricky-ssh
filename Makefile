BIN_DIR := bin
CGO_ENABLED ?= 1

.PHONY: all build test run-private clean

all: build

build:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=$(CGO_ENABLED) go build -trimpath -o $(BIN_DIR)/tricky-ssh-server ./cmd/tricky-ssh-server
	CGO_ENABLED=$(CGO_ENABLED) go build -trimpath -o $(BIN_DIR)/tricky-ssh ./cmd/tricky-ssh

test:
	go test ./...

run-private:
	go run ./cmd/tricky-ssh-server --private --ssh-server localhost:22

clean:
	rm -rf $(BIN_DIR)
