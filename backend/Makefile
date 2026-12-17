BINARY := bin/aetherflow
export AETHERFLOW_ADDRESS ?= 127.0.0.1:18088

.PHONY: run hot build
run hot: export AETHERFLOW_LOCAL_ACCESS ?= true
run hot: export AETHERFLOW_LOCAL_GITHUB_TUN ?= true

run: build
	@exec ./$(BINARY)

hot:
	@exec python3 scripts/hot.py "$(MAKE)" "$(BINARY)"

build:
	@mkdir -p bin
	go build -o $(BINARY) ./cmd/aetherflow

.PHONY: sessions
sessions:
	docker compose -f compose.sessions.yaml up -d --wait
	AETHERFLOW_REDIS_URL=redis://127.0.0.1:16379/0 $(MAKE) hot
