# SPDX-License-Identifier: Apache-2.0

.PHONY: build test validate validate-recipes demo

build:
	go build ./...

test:
	go test -race ./...

validate:
	go run ./cmd/ans-recipe-import --validate templates/remote-mcp/ans.json --template
	go run ./cmd/ans-recipe-import --validate templates/remote-mcp/ans.yaml.example --template
	bash scripts/validate-pr-recipes.sh
	go run ./cmd/ans-recipe-import --validate fixtures/recipes/passing/remote-mcp.json
	go run ./cmd/ans-recipe-import --validate fixtures/recipes/passing/remote-mcp.yaml
	go run ./cmd/ans-recipe-import --validate fixtures/recipes/passing/cli-non-go.json
	go run ./cmd/ans-recipe-import --validate fixtures/recipes/minimal/pre-registration.json

validate-recipes:
	bash scripts/validate-pr-recipes.sh

demo:
	go run ./cmd/mcp-demo
