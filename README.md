# HYSP LLM Router

Route requests to multiple model providers behind one OpenAI-compatible HTTP API.
Choose a model by alias, balance traffic across accounts, and configure fallbacks.
The included dashboard is for the person operating the router.

| Path | Who supplies the credentials? | Who bills for usage? |
| --- | --- | --- |
| **Self-host** (available here) | You bring a provider key and issue local client keys. | Your provider. No HYSP account or credits required. |
| **HYSP hosted** (planned, not open for signup) | Sign in, add prepaid credits, then create a customer API key. | HYSP. Hosted credits and keys will not work on a self-hosted instance. |

## Run locally with Docker Compose

From a fresh checkout, generate two different keys. This command refuses to replace an existing `.env`.

```sh
(
  set -euC
  umask 077
  sed -e "s/^HYSP_LLM_ROUTER_API_KEY=.*/HYSP_LLM_ROUTER_API_KEY=$(openssl rand -hex 32)/" \
      -e "s/^HYSP_LLM_ROUTER_ADMIN_KEY=.*/HYSP_LLM_ROUTER_ADMIN_KEY=$(openssl rand -hex 32)/" \
      .env.example > .env
)
docker compose up --build -d
```

Check the server and list models without making a paid provider request:

```sh
curl -fsS http://127.0.0.1:28473/health
export HYSP_API_KEY="$(sed -n 's/^HYSP_LLM_ROUTER_API_KEY=//p' .env)"
curl -fsS http://127.0.0.1:28473/v1/models -H "Authorization: Bearer $HYSP_API_KEY"
```

### Make your first chat request

Set `UPSTREAM_API_KEY` in `.env` to your provider key and run `docker compose up -d` again.
[config.quickstart.yaml](config.quickstart.yaml) maps `chat` to a single model. Change `base_url`
and `upstream_model` to match your provider. This call may incur provider charges.

```sh
curl -fsS http://127.0.0.1:28473/v1/chat/completions \
  -H "Authorization: Bearer $HYSP_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"chat","messages":[{"role":"user","content":"Say hello."}]}'
```

Use `http://127.0.0.1:28473/v1` as the base URL in an OpenAI-compatible client.
A `401` from the router usually means the client key is missing or wrong. If model discovery
works but chat fails, check the provider key and upstream model access.

### Keys and dashboard

- `HYSP_LLM_ROUTER_API_KEY` authenticates clients. Use it from your server, not public browser code.
- `HYSP_LLM_ROUTER_ADMIN_KEY` is for **Settings** in the [operator dashboard](http://127.0.0.1:8081). Never distribute it to users.
- `UPSTREAM_API_KEY` stays on the router. The placeholder lets the router boot but cannot buy inference.

Compose publishes ports on loopback only. Keep the dashboard, admin routes, metrics and Postgres private.
Do not expose this development stack as a public gateway. Stop it with `docker compose down`.

## Beyond the quickstart

- **Multiple providers, images, speech, video and embeddings:** set `HYSP_CONFIG_FILE=config.example.yaml` in `.env`.
  Edit the [advanced example](config.example.yaml) first. Replace placeholder hosts and projects, and supply each retained provider’s key.
  Older `.env` files without `HYSP_CONFIG_FILE` continue to select the advanced config. Both examples now require client and admin keys for their respective routes.
- **Usage history and per-account keys:** Compose includes Postgres, but the examples do not enable storage by default.
  Enable `database.dsn_env: HYSP_LLM_ROUTER_DB_DSN` and the relevant `usage_tracking.enabled` or `account_keys.enabled` settings.
  Usage history is not a prepaid billing system.
- **Go development:** export the variables named by your config, then run `go run ./cmd/hysp-llm-router -config config.quickstart.yaml`.
  For the dashboard run `npm ci` and `VITE_DEV_PROXY_API=http://127.0.0.1:8080 npm run local` in `frontend/`.
- **Account portal:** not included. Leave `VITE_ACCOUNT_PORTAL_ENABLED` unset unless you deploy a compatible account portal under `/portal/` on your own trusted router origin. This operator integration is not hosted signup.
- [Routing and provider reference](docs/design.md) · [OpenAPI schema](docs/openapi.json)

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

## License

MIT + NO CLAUDE (`MITNC-1.0`). See [LICENSE](LICENSE).
