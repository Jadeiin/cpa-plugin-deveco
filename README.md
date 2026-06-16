# DevEco Plugin

English | [中文](README_CN.md)

A CLIProxyAPI plugin that provides DevEco Code (Huawei) as an upstream provider, routing requests through DevEco's OpenAI-compatible chat completions endpoint.

## Features

- **Executor**: Sends chat-completions requests to DevEco Code's API (`https://cn.devecostudio.huawei.com`)
- **Auth Provider**: Parses and refreshes DevEco credentials (OAuth with JWT + access/refresh tokens)
- **Model Provider**: Lists available DevEco models (static fallback + dynamic fetch)
- **OAuth Login**: Browser-based OAuth flow via DevEco IDE with local callback server

## Supported Models

| Model | Description |
|-------|-------------|
| GLM-5.1 | ZhipuAI GLM 5.1 |

Additional models are fetched dynamically from DevEco's model config API when a valid access token is available. The upstream response structure is `body.inner_models[].model_configs[].model_id`.

## Auth File Format

Create a JSON file in CPA's auth directory:

```json
{
  "type": "deveco",
  "access_token": "your-access-token",
  "refresh_token": "your-refresh-token",
  "jwt_token": "your-jwt-token",
  "user_id": "your-user-id",
  "user_name": "your-user-name"
}
```

Multiple auth files can be placed in the auth directory for multi-account rotation. CPA's scheduler will round-robin across available DevEco credentials.

## OAuth Login Flow

The plugin supports browser-based OAuth login via DevEco IDE:

1. CPA triggers `auth.login.start`, which opens the DevEco login page in the browser
2. User authenticates with their Huawei/DevEco account
3. Browser redirects to a local callback with `tempToken` and `siteId`
4. The `tempToken` is exchanged for a JWT via `authrouter/auth/api/temptoken/check`
5. The JWT is exchanged for access/refresh tokens via `authrouter/auth/api/jwToken/check`
6. Credentials are stored in CPA's auth directory

## Configuration

```yaml
plugins:
  enabled: true
  configs:
    deveco:
      enabled: true
```

## Building

```bash
make build
```

The Makefile chooses the plugin extension from the target platform:

| GOOS | Output |
|------|--------|
| `linux` / `freebsd` | `deveco.so` |
| `darwin` | `deveco.dylib` |
| `windows` | `deveco.dll` |

Release builds can inject the runtime plugin version:

```bash
make build VERSION=0.1.0
```

## Plugin Store Release Assets

The GitHub Actions workflow builds plugin-store-compatible archives for:

| GOOS | GOARCH | Runner |
|------|--------|--------|
| `linux` | `amd64` | `ubuntu-24.04` |
| `linux` | `arm64` | `ubuntu-24.04-arm` |
| `freebsd` | `amd64` | `go-cross/cgo-actions` on `ubuntu-24.04` |
| `darwin` | `amd64` | `macos-15-intel` |
| `darwin` | `arm64` | `macos-15` |
| `windows` | `amd64` | `windows-2025` |
| `windows` | `arm64` | `go-cross/cgo-actions` on `ubuntu-24.04` |

Tag pushes such as `v0.1.0` publish release assets named:

```text
deveco_0.1.0_linux_amd64.zip
deveco_0.1.0_linux_arm64.zip
deveco_0.1.0_freebsd_amd64.zip
deveco_0.1.0_darwin_amd64.zip
deveco_0.1.0_darwin_arm64.zip
deveco_0.1.0_windows_amd64.zip
deveco_0.1.0_windows_arm64.zip
checksums.txt
```

## DevEco API Endpoints

| Endpoint | Description |
|----------|-------------|
| `GET /console/DevEcoIDE/apply` | OAuth login page |
| `GET /authrouter/auth/api/temptoken/check` | Exchange tempToken for JWT |
| `GET /authrouter/auth/api/jwToken/check` | Exchange JWT for access/refresh tokens |
| `GET /codeGenie/modelConfig` | List available models |
| `POST /sse/codeGenie/maas/v2/chat/completions` | Streaming chat completions |
| `POST /sse/codeGenie/maas/v2/no-stream/chat/completions` | Non-streaming chat completions |

## License

Apache License 2.0
