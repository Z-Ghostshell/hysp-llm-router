# hysp-llm-router

OpenAI-compatible HTTP router for chat, images, audio, video, embeddings, and a small operator dashboard.

Secrets stay in the environment. `config.example.yaml` lists env var names, not key values.

## Docker Compose

```sh
cp .env.example .env
docker compose up --build
```

- API: http://127.0.0.1:28473/v1
- Health: http://127.0.0.1:28473/health
- Dashboard: http://127.0.0.1:8081

The dashboard is same-origin with its own nginx, which proxies `/v1`, `/v2`, `/images`, `/health`, `/metrics`, and `/openapi.json` to the router. Paste an admin key in Settings when `router.admin_api_key_env` is set.

Postgres is included for usage history and account keys. The example config leaves `database` commented out, so the router starts without it. Uncomment `database.dsn_env: HYSP_LLM_ROUTER_DB_DSN` in your config when you want that store. Compose already sets the DSN to the `postgres` service.

Provider keys named in `config.example.yaml` must be non-empty or the process exits at startup. Compose substitutes `local-dev-placeholder` when a variable is unset so the stack can boot. Replace those with real keys before calling a vendor.

## Run on the host

```sh
export AZURE_OPENAI_API_KEY_A=...
export VERTEXAI_API_KEY_D=...
export VERTEXAI_API_KEY_E=...
# plus any other api_key_env names you keep in the config

go run ./cmd/hysp-llm-router -config config.example.yaml
```

The binary listens on `:8080` with the example config. Dashboard, from `frontend/`:

```sh
npm ci
npm run local
```

Vite listens on port 18473 and proxies API calls to `http://127.0.0.1:28473`. Point it at a host-run router by setting `VITE_DEV_PROXY_API=http://127.0.0.1:8080`.

## Tour

Operator views from a running router. Peer host names in these shots are placeholders.

![Overview: health, the configured model list, and peer exchange](docs/images/overview.png)

![Usage: request volume, token counts, and the hourly trend](docs/images/usage.png)

![Quotas: live rate-limit windows](docs/images/quotas.png)

![Models: chat, realtime, and embedding catalogs](docs/images/models.png)

![Models: image, audio, video, and OCR catalogs](docs/images/models-audio.png)

![Chat playground](docs/images/chat.png)

![Image playground](docs/images/image.png)

![Audio playground: speech and TTS](docs/images/audio.png)

## Configuration

Copy `config.example.yaml` and replace `YOUR_RESOURCE` and `your-gcp-project` with your own accounts. One provider row is `id`, `kind`, `base_url` or `project_id`, and `api_key_env`. Model rows point at those providers.

Behavior reference: [docs/design.md](docs/design.md).

## License

MIT + NO CLAUDE (`MITNC-1.0`). See [LICENSE](LICENSE).
