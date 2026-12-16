BINARY := bin/aetherflow
export AETHERFLOW_ADDRESS ?= 127.0.0.1:18088

.PHONY: run hot build

run: build
	@exec ./$(BINARY)

hot:
	@exec python3 scripts/hot.py "$(MAKE)" "$(BINARY)"

build:
	@mkdir -p bin
	go build -o $(BINARY) ./cmd/aetherflow
