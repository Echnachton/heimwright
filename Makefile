.PHONY: all generate web server desktop check test dev-oidc dev

all: web server

# TypeScript types from the Go structs. "?" comes from YAML omitempty tags, but
# the JSON API always sends every field.
generate:
	go tool tygo generate
	sed -i.bak -E 's/^(  [a-z][A-Za-z]*)\?:/\1:/' packages/ui/src/types/*.ts && rm packages/ui/src/types/*.bak

web:
	rm -rf web/dist/assets
	npm run build -w web

server:
	CGO_ENABLED=0 go build -o bin/heimwright-server ./cmd/heimwright-server

# Needs the WebKitGTK 6.0 and GTK 4 development packages on Linux.
desktop:
	rm -rf desktop/frontend/dist/assets
	npm run build -w desktop/frontend
	go build -tags desktop,production -o bin/heimwright ./desktop

check:
	test -z "$$(gofmt -l cmd internal desktop/main.go web/embed.go)"
	go vet ./...
	npm run check -w web
	npm run check -w desktop/frontend

test:
	go test ./...
	npm test -w web

# A local OIDC provider. Sign in as ada@example.com or eve@example.com, password "password".
dev-oidc:
	docker compose -f dev/compose.yml up -d

dev:
	HEIMWRIGHT_OIDC_ISSUER=http://localhost:5556/dex HEIMWRIGHT_OIDC_CLIENT_ID=heimwright \
	HEIMWRIGHT_OIDC_CLIENT_SECRET=dev-only-secret HEIMWRIGHT_SIGNUPS=open \
	go run ./cmd/heimwright-server
