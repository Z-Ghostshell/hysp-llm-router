# MiniMax H3 v2 routes (`POST /v2/video_generation`)

The router exposes a **transparent MiniMax H3 v2 proxy** to a local **h3-api** (or a future MiniMax cloud base). Inbound paths match the vendor:

| Method & path | Upstream |
|---------------|----------|
| `POST /v2/video_generation` | `POST {base_url}/v2/video_generation` |
| `GET /v2/query/video_generation/{task_id}` | `GET {base_url}/v2/query/video_generation/{task_id}` |
| `DELETE /v2/video_generation/{task_id}` | `DELETE {base_url}/v2/video_generation/{task_id}` |
| `GET /v2/files/{file_id}` | `GET {base_url}/v2/files/{file_id}` |

- **`kind: minimax`**. Logical model **`minimax-h3-local`**, **`upstream_model: MiniMax-H3`**. **`client_apis: [minimax_video]`**.
- **`base_url`**: required (e.g. `https://api.example.com`). Local h3-api has no auth; **`api_key_env` may be omitted**.
- **Body**: MiniMax v2 JSON. The router rewrites **`model`** to **`upstream_model`**. It does **not** rewrite **`resolution`** — that is an h3-api **local canvas id** (`640x480`, `864x480`, …), not MiniMax cloud `768P`/`2K`. Local **`quality`** (`turbo` / `base` 20-step) is passed through as an h3-api extension (`turbo` is 8-step on FL2VA and 4-step on R2VA).
- **Create 429**: h3-api FIFO is full (`H3_QUEUE_SIZE`, default 200 unfinished). The router retries create a few times (2s apart) and does **not** trip the 429 breaker (busy is expected). Query/download/delete use **`X-Route-Affinity`** from create.
- **Query `content.url`**: rewritten to the **router origin** `/v2/files/{file_id}` so clients download through the router, not the cluster-internal h3-api host.
- GET query/file may pass **`?model=minimax-h3-local`**. If omitted and exactly one MiniMax video model is configured, that id is used.

Dashboard: Video page **Local MiniMax H3** tab.

## Task lifecycle tracking

Create returns as soon as h3-api has queued the job. The usage row written at create (`llm_usage_records`, modality `video`) is only that HTTP call: `total_ms` is the create round trip, `units` is 1 video, `unit_secondary` is the requested duration, and `usage_json` carries the request (`mode`, `resolution`, `quality`, `ratio`, prompt length, reference counts) plus `create_retries`, `queue_ahead`, and `base_status_msg`.

When `usage_tracking` is enabled, the router also inserts `llm_video_tasks` and polls h3-api until the task finishes. Polling is batched: one `POST /v1/tasks/query` per provider every `poll_interval` (default 30s), up to `batch_size` tasks (default 100). The delay only affects when the row updates. Durations come from h3-api timestamps, not from the poll interval.

| Field | Meaning |
|---|---|
| `queue_wait_ms` | `started_at - enqueued_at`. Time sitting in the FIFO before the GPU worker starts. |
| `run_ms` | `finished_at - started_at`. Time the worker spends on the task, including input prep and the GPU executor. |
| `e2e_ms` | Create HTTP time plus `finished_at - enqueued_at`. |
| `gpu_exec_ms` | h3-api `elapsed_s` (PromptExecutor only). |
| `prepare_ms` | Time from worker start until `generate` is called. |
| `cold_start` | Weights were not loaded when the worker picked up the task. |
| `timing_source` | `upstream` when those timestamps were present. `observed` when an older h3-api had none: queue and run are split by when the router first saw `Processing`, and end-to-end is measured from create. |

A task still open after `max_track_age` (default 24h), or missing from h3-api (TTL sweep or delete), is marked `Lost`. `DELETE /v2/video_generation/{task_id}` through the router marks the row `Cancelled`. Query and file downloads stay passthrough and do not write usage rows.

Admin: `GET /v1/admin/usage/video-tasks` and `GET /v1/admin/usage/video-tasks/summary`. The Usage page **video** modality has a **Tasks** tab with queue/run p50 and p95. Histograms: `hysp_llm_router_video_queue_wait_seconds`, `hysp_llm_router_video_run_seconds`, `hysp_llm_router_video_e2e_seconds`.

The local canvas table and reference-image path live with the h3-api service.
