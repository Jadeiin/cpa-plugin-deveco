# DevEco 插件

[English](README.md) | 中文

一个 CLIProxyAPI 插件，提供 DevEco Code（华为）作为上游提供者，通过 DevEco 兼容 OpenAI 的 chat completions 端点路由请求。

## 功能

- **执行器**：向 DevEco Code API（`https://cn.devecostudio.huawei.com`）发送 chat-completions 请求
- **认证提供者**：解析和刷新 DevEco 凭证（OAuth，使用 JWT + access/refresh token）
- **模型提供者**：列出可用的 DevEco 模型（静态回退 + 动态获取）
- **OAuth 登录**：通过 DevEco IDE 的浏览器 OAuth 流程，带本地回调服务器

## 支持的模型

| 模型 ID | 类型 | 上下文 | 输出上限 | 推理 | 说明 |
|---------|------|--------|----------|------|------|
| `glm-5` | 文本 | 200K | 131K | ✅ | 智谱 GLM-5，支持工具调用 |
| `GLM-5.1` | 文本 | 170K | 131K | ✅ | **默认模型**，50次/分钟 |
| `deepseek-v3.2` | 文本 | 64K | 8K | ✅ | DeepSeek V3.2（14个别名路由到此） |
| `Qwen2.5-VL-72B` | 文本+图片 | 32K | 8K | ❌ | 多模态视觉 |
| `Qwen3_VL_235B_A22B_Instruct` | 文本+图片 | 32K | 8K | ❌ | 多模态视觉 |

> **别名说明**：`deepseek-r1`、`qwen3-235b`、`qwen3-30b`、`glm-4-plus`、`glm-4-flash`、`doubao-pro-128k`、`yi-large`、`moonshot-v1-128k`、`ernie-4.0`、`claude-3-sonnet`、`claude-3-haiku`、`llama3.1-405b`、`mistral-large`、`gemma-2-27b`、`pangu-5` 全部路由到 `deepseek-v3.2`，并非独立模型。

当有有效的 access token 时，可能会通过 DevEco 的模型配置 API（`/codeGenie/modelConfig`）动态获取更多可用模型。

## 认证文件格式

在 CPA 的 auth 目录中创建 JSON 文件：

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

可以在 auth 目录中放置多个认证文件实现多账号轮换。CPA 的调度器会跨可用的 DevEco 凭证进行轮询。

## OAuth 登录流程

插件支持通过 DevEco IDE 的浏览器 OAuth 登录：

1. CPA 触发 `auth.login.start`，在浏览器中打开 DevEco 登录页面
2. 用户使用华为/DevEco 账号进行身份验证
3. 浏览器重定向到本地回调，携带 `tempToken` 和 `siteId`
4. `tempToken` 通过 `authrouter/auth/api/temptoken/check` 交换为 JWT
5. JWT 通过 `authrouter/auth/api/jwToken/check` 交换为 access/refresh token
6. 凭证存储在 CPA 的 auth 目录中

## 配置

```yaml
plugins:
  enabled: true
  configs:
    deveco:
      enabled: true
```

## 构建

```bash
make build
```

Makefile 根据目标平台选择插件扩展名：

| GOOS | 输出 |
|------|------|
| `linux` / `freebsd` | `deveco.so` |
| `darwin` | `deveco.dylib` |
| `windows` | `deveco.dll` |

Release 构建可以注入运行时插件版本：

```bash
make build VERSION=0.1.0
```

## 插件商店 Release 资产

GitHub Actions 工作流为以下平台构建兼容插件商店的归档：

| GOOS | GOARCH | Runner |
|------|--------|--------|
| `linux` | `amd64` | `ubuntu-24.04` |
| `linux` | `arm64` | `ubuntu-24.04-arm` |
| `freebsd` | `amd64` | `go-cross/cgo-actions` on `ubuntu-24.04` |
| `darwin` | `amd64` | `macos-15-intel` |
| `darwin` | `arm64` | `macos-15` |
| `windows` | `amd64` | `windows-2025` |
| `windows` | `arm64` | `go-cross/cgo-actions` on `ubuntu-24.04` |

推送 `v0.1.0` 等标签时发布名为以下格式的 release 资产：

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

## DevEco API 端点

| 端点 | 描述 |
|------|------|
| `GET /console/DevEcoIDE/apply` | OAuth 登录页面 |
| `GET /authrouter/auth/api/temptoken/check` | 用 tempToken 换取 JWT |
| `GET /authrouter/auth/api/jwToken/check` | 用 JWT 换取 access/refresh token |
| `GET /codeGenie/modelConfig` | 获取可用模型列表 |
| `POST /sse/codeGenie/maas/v2/chat/completions` | 流式 chat completions |
| `POST /sse/codeGenie/maas/v2/no-stream/chat/completions` | 非流式 chat completions |

## 许可证

Apache License 2.0
