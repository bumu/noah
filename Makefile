SERVICE := noah

all: help

help: ## Show help messages
	@echo "Container - ${SERVICE} "
	@echo
	@echo "Usage:\tmake COMMAND"
	@echo
	@echo "Commands:"
	@sed -n '/##/s/\(.*\):.*##/  \1#/p' ${MAKEFILE_LIST} | grep -v "MAKEFILE_LIST" | column -t -c 2 -s '#'

.PHONY: init
init:  ## Init project
	go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	go install github.com/go-kratos/kratos/cmd/protoc-gen-go-http/v2@latest
	go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv3@latest
	go install github.com/google/wire/cmd/wire@latest
	go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@latest
	go install github.com/PaulXu-cn/go-mod-graph-chart/gmchart@latest
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.28.1
	go install github.com/lyft/protoc-gen-star/protoc-gen-debug@latest
	go get github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv3/options

.PHONY: buf
buf: ## Generate protobuf Go code and OpenAPI 3.1 specs
	rm -rf output/openapiv3
	cd apis && buf generate

local: ## Run service locally 
	go run cmd/noah/main.go run -c configs/config.local.yaml

.PHONY: build
build: ## Build or rebuild docker image
	#docker compose build --no-cache
	#docker compose build ${SERVICE}
	docker compose -f build/docker-compose.yaml build ${SERVICE}

up:
	docker compose up -d ${SERVICE} --force-recreate

start:
	docker compose start ${SERVICE}

stop:
	docker compose stop ${SERVICE}

bash: ## Enter bash
	docker compose exec ${SERVICE} bash

logs:
	docker compose logs -f ${SERVICE}

dbup:
	docker compose up -d ${SERVICE}-db --force-recreate

dbbash:
	docker compose exec ${SERVICE}-db bash
