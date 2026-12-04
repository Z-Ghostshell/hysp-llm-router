# LTX native routes (`POST /v1/native/ltx/…`)

The router exposes **transparent JSON proxies** to [Lightricks LTX](https://docs.ltx.video/). Each inbound path mirrors the vendor’s **`POST /v1/{operation}`** after auth and model routing.

## Inbound (hysp-llm-router)

| Method & path | Upstream (typical) |
|---------------|--------------------|
| `POST /v1/native/ltx/text-to-video` | `POST {base_url}/text-to-video` |
| `POST /v1/native/ltx/image-to-video` | `POST {base_url}/image-to-video` |
| `POST /v1/native/ltx/audio-to-video` | `POST {base_url}/audio-to-video` |
| `POST /v1/native/ltx/extend` | `POST {base_url}/extend` |
| `POST /v1/native/ltx/retake` | `POST {base_url}/retake` |

- **`base_url`**: provider YAML `base_url`, commonly `https://api.ltx.video/v1`.
- **Auth**: router uses the configured LTX provider key; clients use the normal **router** API key on the inbound call.
- **Body**: vendor JSON. The router ensures a logical **`model`** is present when needed, then rewrites **`model`** to **`upstream_model`** / account overrides before forwarding.
- **Response**: usually **`application/octet-stream`** (MP4); errors are often vendor JSON.

## Vendor request shapes (summary)

The **canonical spec** is the vendor OpenAPI:

- Human docs: [docs.ltx.video](https://docs.ltx.video/)
- Machine-readable: [OpenAPI JSON](https://docs.ltx.video/openapi.json)

Per-operation **required** fields (current vendor schema; always re-check the OpenAPI above):

| Operation | Required JSON fields (high level) |
|-----------|-------------------------------------|
| `text-to-video` | `prompt`, `model`, **`duration`** (seconds, integer), **`resolution`** (string, e.g. `1920x1080`) |
| `image-to-video` | `image_uri`, `prompt`, `model`, **`duration`**, **`resolution`** |
| `audio-to-video` | **`audio_uri`** (and either `prompt` or `image_uri` per schema) |
| `extend` | **`video_uri`**, **`duration`** (seconds to extend); optional `prompt`, `mode`, `model`, … |
| `retake` | **`video_uri`**, **`start_time`**, **`duration`** (segment length); optional `prompt`, `mode`, `model`, … |

Optional fields include **`fps`**, `generate_audio`, `camera_motion`, etc., depending on operation (see vendor docs).

### `fps` vs model family (common 400)

The vendor OpenAPI lists **`fps`** default **24**. That matches **LTX-2.3** at 1080p (24 and 25 are allowed) but **not** **LTX-2** models such as **`ltx-2-fast`**: at **`1920x1080`** those only allow **25** or **50** fps ([supported models](https://docs.ltx.video/models)). If you omit **`fps`**, the server may apply the 24 default and return an error like *FPS 24 is not supported by model ltx-2-fast at resolution 1920x1080*. Set **`"fps": 25`** (or **50** per the matrix) when using **LTX-2** at 1080p.

### Common 400 error

If the vendor returns an error such as **`duration is required`**, the body is missing a mandatory field for that operation (e.g. `text-to-video` without **`duration`** and **`resolution`**).

## Dashboard

The **Video** page **LTX native** tab loads a **template JSON per operation** so the default request matches vendor requirements. Use **Reset template** after edits to restore the sample for the current operation.

## See also

- Router `kind: ltx` and `ForwardLTX` in `internal/upstream/forward.go`
- Allowed segments in `internal/router/ltx_route.go` (`AllowedLTXNativeSegments`)
