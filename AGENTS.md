# AGENTS.md

Repository instructions for AI coding agents working on `noah`.

## Overview & Layout
- Go service (`go.mod` module `noah`) using `cobra`, `viper`, `uber/fx`, `chi/v5`, `gorm`, and `buf`.
- Binary entrypoint is `cmd/noah/main.go` (there is no root `main.go`).
- Active modules wired in `cmd/run.go` / `internal/bootstrap`: `default`, `apigw`, `sgw`, `security`, `notification`, `infra`, `company`, `user`. Other `apps/*` directories (`audit`, `delivery`, `mall`, `payment`, `promotion`, `report`, `strategy`, `supply`, `yummy`) are scaffold placeholders—do not wire them unless requested.
- `gen/`, `output/`, and `configs/` are gitignored. Tracked example config lives at `configs/config.exmaple.yaml` (stage edits with `git add -u configs/config.exmaple.yaml`).

## Protobuf & OpenAPI Workflow
- API definitions live under `apis/` and use **`protoc-gen-openapiv3`** (OpenAPI 3.1.0), NOT `protoc-gen-openapiv2`.
- Annotations use `protoc-gen-openapiv3/options/annotations.proto` (`openapiv3_document`, `openapiv3_tag`, `openapiv3_operation`, `openapiv3_schema`, `openapiv3_field`) plus proto leading comments.
- `make buf` runs `buf generate` and emits per-module OpenAPI 3.1.0 JSON files under `output/openapiv3/**/*.openapi.json` (no single-file merge step).
- After editing `.proto` files, run `cd apis && buf format -w && buf build` and `make buf` from the repo root. Do not hand-edit `gen/` or `output/`.

## Runtime & Memory Constraints (~200MB Container)
- Production runs in a ~200MB container (`build/Dockerfile` uses `airdb/rustbox:latest`).
- The dual-stack IP database (`/data/ipdb/ip_dualstack.ipdb`, configured via `ipdb.path` or `IPDB_PATH`) can be ~300MB. **Never** load `.ipdb` or large data files entirely into the Go heap (`os.ReadFile` / `ipdb.NewCity`). Always use the on-demand `os.File.ReadAt` reader with bounded LRU cache in `pkg/ipkit/ipip.go`.
- Keep DB connection pool sizes bounded in `internal/dbmod/db.go`.

## Security & HTTP Conventions
- Direct HTTP handlers use snake_case JSON request bodies; always return immediately with an appropriate HTTP status code on error (`http.Error(..., status); return`).
- Never expose secrets or credentials in JSON responses: mark password/token GORM fields with `json:"-"` and generate secret keys with `crypto/rand` (never `math/rand`).
- Sanitize all uploaded/downloaded filenames (`filepath.Base`, strip separators, verify resolved path stays strictly inside the base directory) and encode responses with `encoding/json/v2` (`json.MarshalWrite` / `json.UnmarshalRead`).
- CORS uses an explicit allowlist (`cors.allowed_origins` / `CORS_ALLOWED_ORIGINS` plus `auth.frontend_base_url` origin)—never re-enable `AllowOriginFunc: return true` with `AllowCredentials: true`.
- `/internal/debug/pprof/*` must remain restricted to loopback unless `ENABLE_PPROF=true` is explicitly set.

## Verification & Changelog
- Before committing, run:
  ```sh
  go test -race ./...
  go build -buildvcs=false ./...
  ```
- Record meaningful daily changes in `changelog/YYYY-MM-DD.md`.
