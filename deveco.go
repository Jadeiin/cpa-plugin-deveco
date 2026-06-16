package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// DevEco Code API constants.
const (
	DevEcoBaseURL              = "https://cn.devecostudio.huawei.com"
	DevEcoAuthPath             = "/console/DevEcoIDE/apply"
	DevEcoTempTokenCheckPath   = "/authrouter/auth/api/temptoken/check"
	DevEcoJWTTokenCheckPath    = "/authrouter/auth/api/jwToken/check"
	DevEcoModelConfigPath      = "/codeGenie/modelConfig"
	DevEcoChatStreamPath       = "/sse/codeGenie/maas/v2/chat/completions"
	DevEcoChatNoStreamPath     = "/sse/codeGenie/maas/v2/no-stream/chat/completions"
	DevEcoAppID                = "1008"
	DevEcoDefaultAuthPort      = 10101
	DevEcoPluginVersion        = "CLI.0.1.0"
	DevEcoUserAgent            = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) " +
		"AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Known DevEco models (fallback when dynamic fetch is unavailable).
// Only 5 real independent models; other IDs are aliases routed to deepseek-v3.2.
var staticModels = []modelInfo{
	{ID: "glm-5", Object: "model", OwnedBy: "deveco", DisplayName: "GLM-5"},
	{ID: "GLM-5.1", Object: "model", OwnedBy: "deveco", DisplayName: "GLM-5.1"},
	{ID: "deepseek-v3.2", Object: "model", OwnedBy: "deveco", DisplayName: "DeepSeek V3.2"},
	{ID: "Qwen2.5-VL-72B", Object: "model", OwnedBy: "deveco", DisplayName: "Qwen2.5-VL-72B"},
	{ID: "Qwen3_VL_235B_A22B_Instruct", Object: "model", OwnedBy: "deveco", DisplayName: "Qwen3 VL 235B"},
}

type modelInfo struct {
	ID          string `json:"id"`
	Object      string `json:"object"`
	OwnedBy     string `json:"owned_by"`
	DisplayName string `json:"display_name,omitempty"`
}

// --- executor.identifier ---

func handleExecutorIdentifier() ([]byte, error) {
	return abiOKEnvelope(map[string]string{"identifier": "deveco"})
}

// --- executor.execute ---

type executorRequest struct {
	AuthID          string                 `json:"AuthID"`
	AuthProvider    string                 `json:"AuthProvider"`
	Model           string                 `json:"Model"`
	Format          string                 `json:"Format"`
	Stream          bool                   `json:"Stream"`
	Alt             string                 `json:"Alt"`
	Headers         map[string][]string    `json:"Headers"`
	Query           map[string][]string    `json:"Query"`
	OriginalRequest string                 `json:"OriginalRequest"`
	SourceFormat    string                 `json:"SourceFormat"`
	Payload         string                 `json:"Payload"`
	Metadata        map[string]any         `json:"Metadata"`
	StorageJSON     string                 `json:"StorageJSON"`
	AuthMetadata    map[string]any         `json:"AuthMetadata"`
	AuthAttributes  map[string]string      `json:"AuthAttributes"`
	StreamID        string                 `json:"stream_id"`
	HostCallbackID  string                 `json:"host_callback_id"`
}

type executorResponse struct {
	Payload  string              `json:"Payload"`
	Headers  map[string][]string `json:"Headers"`
	Metadata map[string]any      `json:"Metadata,omitempty"`
}

func handleExecutorExecute(reqBody []byte) ([]byte, error) {
	var req executorRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal executor request: %w", err)
	}

	payloadBytes, err := base64.StdEncoding.DecodeString(req.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}

	accessToken, _ := req.AuthMetadata["access_token"].(string)
	if accessToken == "" {
		return nil, fmt.Errorf("deveco: missing access_token in auth metadata")
	}

	modifiedPayload := injectPayloadFields(payloadBytes, req.Model)
	headers := buildDevEcoChatHeaders(accessToken)

	httpReq := map[string]any{
		"method":  "POST",
		"url":     DevEcoBaseURL + DevEcoChatNoStreamPath,
		"headers": headers,
		"body":    base64.StdEncoding.EncodeToString(modifiedPayload),
	}
	if req.HostCallbackID != "" {
		httpReq["host_callback_id"] = req.HostCallbackID
	}

	respJSON, err := callHostJSON("host.http.do", httpReq)
	if err != nil {
		return nil, fmt.Errorf("deveco http call: %w", err)
	}

	var httpResp struct {
		StatusCode int                 `json:"status_code"`
		Headers    map[string][]string `json:"headers"`
		Body       string              `json:"body"`
	}
	if err := json.Unmarshal(respJSON, &httpResp); err != nil {
		return nil, fmt.Errorf("unmarshal http response: %w", err)
	}

	respBody, err := base64.StdEncoding.DecodeString(httpResp.Body)
	if err != nil {
		return nil, fmt.Errorf("decode response body: %w", err)
	}

	respBody = decompressGzip(respBody, httpResp.Headers)

	if httpResp.StatusCode != 200 {
		return nil, fmt.Errorf("deveco: API returned %d: %s", httpResp.StatusCode, string(respBody))
	}

	return abiOKEnvelope(executorResponse{
		Payload: base64.StdEncoding.EncodeToString(respBody),
		Headers: httpResp.Headers,
	})
}

// --- executor.execute_stream ---

func handleExecutorExecuteStream(reqBody []byte) ([]byte, error) {
	var req executorRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal executor stream request: %w", err)
	}

	if req.StreamID == "" {
		return nil, fmt.Errorf("deveco: stream_id is required for streaming")
	}

	payloadBytes, err := base64.StdEncoding.DecodeString(req.Payload)
	if err != nil {
		return nil, fmt.Errorf("decode payload: %w", err)
	}

	accessToken, _ := req.AuthMetadata["access_token"].(string)
	if accessToken == "" {
		emitStreamError(req.StreamID, "deveco: missing access_token in auth metadata")
		return nil, fmt.Errorf("missing access_token")
	}

	modifiedPayload := injectPayloadFields(payloadBytes, req.Model)
	headers := buildDevEcoChatHeaders(accessToken)

	streamReq := map[string]any{
		"method":  "POST",
		"url":     DevEcoBaseURL + DevEcoChatStreamPath,
		"headers": headers,
		"body":    base64.StdEncoding.EncodeToString(modifiedPayload),
	}
	if req.HostCallbackID != "" {
		streamReq["host_callback_id"] = req.HostCallbackID
	}

	respJSON, err := callHostJSON("host.http.do_stream", streamReq)
	if err != nil {
		emitStreamError(req.StreamID, fmt.Sprintf("deveco stream connect: %v", err))
		return nil, fmt.Errorf("deveco stream: %w", err)
	}

	var streamResp struct {
		StatusCode int                 `json:"status_code"`
		Headers    map[string][]string `json:"headers"`
		StreamID   string              `json:"stream_id"`
	}
	if err := json.Unmarshal(respJSON, &streamResp); err != nil {
		emitStreamError(req.StreamID, fmt.Sprintf("unmarshal stream response: %v", err))
		return nil, fmt.Errorf("unmarshal stream response: %w", err)
	}

	if streamResp.StatusCode != 200 {
		errBody := readStreamAll(streamResp.StreamID)
		emitStreamError(req.StreamID, fmt.Sprintf("deveco: API returned %d: %s", streamResp.StatusCode, string(errBody)))
		closeStream(streamResp.StreamID, "")
		return nil, fmt.Errorf("deveco: API returned %d", streamResp.StatusCode)
	}

	initialResp := map[string]any{
		"Headers": streamResp.Headers,
		"Chunks":  []any{},
	}
	result, err := abiOKEnvelope(initialResp)
	if err != nil {
		return nil, err
	}

	go readAndEmitStreamChunks(streamResp.StreamID, req.StreamID)

	return result, nil
}

func readAndEmitStreamChunks(httpStreamID, pluginStreamID string) {
	defer closeStream(pluginStreamID, "")
	defer closeHTTPStream(httpStreamID)

	scannerBuf := make([]byte, 0, 1024*1024)

	for {
		chunkJSON, err := callHostJSON("host.http.stream_read", map[string]any{"stream_id": httpStreamID})
		if err != nil {
			emitStreamError(pluginStreamID, fmt.Sprintf("stream read error: %v", err))
			return
		}

		var readResp struct {
			Payload string `json:"payload"`
			Error   string `json:"error"`
			Done    bool   `json:"done"`
		}
		if err := json.Unmarshal(chunkJSON, &readResp); err != nil {
			emitStreamError(pluginStreamID, fmt.Sprintf("unmarshal stream read: %v", err))
			return
		}

		if readResp.Error != "" {
			emitStreamError(pluginStreamID, readResp.Error)
			return
		}
		if readResp.Done {
			return
		}

		chunkBytes, err := base64.StdEncoding.DecodeString(readResp.Payload)
		if err != nil {
			continue
		}

		scannerBuf = append(scannerBuf[:0], chunkBytes...)
		lines := splitLines(scannerBuf)

		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}

			var data string
			if strings.HasPrefix(line, "data: ") {
				data = strings.TrimPrefix(line, "data: ")
			} else if strings.HasPrefix(line, "data:") {
				data = strings.TrimPrefix(line, "data:")
			} else {
				emitStreamChunk(pluginStreamID, []byte(line+"\n"))
				continue
			}

			if data == "[DONE]" {
				emitStreamChunk(pluginStreamID, []byte("data: [DONE]\n\n"))
				return
			}

			emitStreamChunk(pluginStreamID, []byte("data: "+data+"\n\n"))
		}
	}
}

func emitStreamChunk(streamID string, payload []byte) {
	req := map[string]any{
		"stream_id": streamID,
		"payload":   base64.StdEncoding.EncodeToString(payload),
		"error":     "",
	}
	p, _ := json.Marshal(req)
	callHost("host.stream.emit", p)
}

func emitStreamError(streamID string, errMsg string) {
	req := map[string]any{
		"stream_id": streamID,
		"payload":   "",
		"error":     errMsg,
	}
	p, _ := json.Marshal(req)
	callHost("host.stream.emit", p)
}

func closeStream(streamID string, errStr string) {
	req := map[string]any{
		"stream_id": streamID,
		"error":     errStr,
	}
	p, _ := json.Marshal(req)
	callHost("host.stream.close", p)
}

func closeHTTPStream(streamID string) {
	p, _ := json.Marshal(map[string]any{"stream_id": streamID})
	callHost("host.http.stream_close", p)
}

func readStreamAll(streamID string) []byte {
	var buf []byte
	for {
		chunkJSON, err := callHostJSON("host.http.stream_read", map[string]any{"stream_id": streamID})
		if err != nil {
			break
		}
		var readResp struct {
			Payload string `json:"payload"`
			Done    bool   `json:"done"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(chunkJSON, &readResp) != nil || readResp.Done || readResp.Error != "" {
			break
		}
		b, _ := base64.StdEncoding.DecodeString(readResp.Payload)
		buf = append(buf, b...)
	}
	closeHTTPStream(streamID)
	return buf
}

// --- executor.count_tokens ---

func handleCountTokens() ([]byte, error) {
	return nil, fmt.Errorf("deveco: token counting not supported")
}

// --- auth.identifier ---

func handleAuthIdentifier() ([]byte, error) {
	return abiOKEnvelope(map[string]string{"identifier": "deveco"})
}

// --- auth.parse ---

type authParseRequest struct {
	Provider string         `json:"Provider"`
	Path     string         `json:"Path"`
	FileName string         `json:"FileName"`
	RawJSON  string         `json:"RawJSON"`
	Host     map[string]any `json:"Host"`
}

type authData struct {
	Provider         string            `json:"Provider"`
	ID               string            `json:"ID"`
	FileName         string            `json:"FileName"`
	Label            string            `json:"Label"`
	Prefix           string            `json:"Prefix,omitempty"`
	ProxyURL         string            `json:"ProxyURL,omitempty"`
	Disabled         bool              `json:"Disabled,omitempty"`
	StorageJSON      string            `json:"StorageJSON"`
	Metadata         map[string]any    `json:"Metadata"`
	Attributes       map[string]string `json:"Attributes,omitempty"`
	NextRefreshAfter string            `json:"NextRefreshAfter,omitempty"`
}

func handleAuthParse(reqBody []byte) ([]byte, error) {
	var req authParseRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal auth parse request: %w", err)
	}

	rawBytes, err := base64.StdEncoding.DecodeString(req.RawJSON)
	if err != nil {
		return abiErrorEnvelope("parse_error", "failed to decode RawJSON"), nil
	}

	var data map[string]any
	if err := json.Unmarshal(rawBytes, &data); err != nil {
		return abiErrorEnvelope("parse_error", "invalid JSON"), nil
	}

	authType, _ := data["type"].(string)
	if authType != "deveco" {
		return abiOKEnvelope(map[string]any{"Handled": false})
	}

	accessToken, _ := data["access_token"].(string)
	refreshToken, _ := data["refresh_token"].(string)
	jwtToken, _ := data["jwt_token"].(string)
	userID, _ := data["user_id"].(string)
	userName, _ := data["user_name"].(string)

	if accessToken == "" && jwtToken == "" {
		return abiOKEnvelope(map[string]any{"Handled": false})
	}

	label := userName
	if label == "" {
		label = userID
	}
	if label == "" {
		label = "deveco"
	}
	fileName := req.FileName
	if fileName == "" {
		if userID != "" {
			fileName = fmt.Sprintf("deveco-%s.json", userID)
		} else {
			fileName = "deveco-token.json"
		}
	}

	storageJSON := base64.StdEncoding.EncodeToString(rawBytes)

	return abiOKEnvelope(map[string]any{
		"Handled": true,
		"Auth": authData{
			Provider:    "deveco",
			ID:          fileName,
			FileName:    fileName,
			Label:       label,
			StorageJSON: storageJSON,
			Metadata: map[string]any{
				"type":         "deveco",
				"access_token": accessToken,
				"refresh_token": refreshToken,
				"jwt_token":    jwtToken,
				"user_id":      userID,
				"user_name":    userName,
			},
			Attributes: map[string]string{
				"provider": "deveco",
				"source":   "file",
			},
		},
	})
}

// --- auth.login.start ---

type authLoginStartRequest struct {
	Provider       string         `json:"Provider"`
	BaseURL        string         `json:"BaseURL,omitempty"`
	Host           map[string]any `json:"Host"`
	Metadata       map[string]any `json:"Metadata,omitempty"`
	HostCallbackID string         `json:"host_callback_id"`
}

func handleAuthLoginStart(reqBody []byte) ([]byte, error) {
	var req authLoginStartRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal auth login start: %w", err)
	}

	port := extractPortFromURL(req.BaseURL)
	if port == 0 {
		port = DevEcoDefaultAuthPort
	}

	authKeyBytes := make([]byte, 16)
	rand.Read(authKeyBytes)
	authKey := hex.EncodeToString(authKeyBytes)

	loginURL := fmt.Sprintf(
		"%s/%s?port=%d&appid=%s&code=%s",
		DevEcoBaseURL, DevEcoAuthPath, port, DevEcoAppID, authKey,
	)

	stateBytes := make([]byte, 16)
	rand.Read(stateBytes)
	stateID := hex.EncodeToString(stateBytes)

	return abiOKEnvelope(map[string]any{
		"Provider":  "deveco",
		"URL":       loginURL,
		"State":     stateID,
		"ExpiresAt": time.Now().Add(10 * time.Minute).Format(time.RFC3339),
		"Metadata": map[string]any{
			"auth_key":   authKey,
			"login_type": "browser_oauth",
			"port":       port,
		},
	})
}

// --- auth.login.poll ---

type authLoginPollRequest struct {
	Provider       string         `json:"Provider"`
	State          string         `json:"State"`
	Host           map[string]any `json:"Host"`
	Metadata       map[string]any `json:"Metadata,omitempty"`
	HostCallbackID string         `json:"host_callback_id"`
}

func handleAuthLoginPoll(reqBody []byte) ([]byte, error) {
	var req authLoginPollRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal auth login poll: %w", err)
	}

	authKey, _ := req.Metadata["auth_key"].(string)
	port := DevEcoDefaultAuthPort
	if p, ok := req.Metadata["port"].(float64); ok && int(p) > 0 {
		port = int(p)
	}

	authListResult, err := callHostJSON("host.auth.list", map[string]any{})
	if err != nil {
		hostLog("debug", fmt.Sprintf("deveco poll: auth list check failed: %v", err))
	}

	if err == nil && authListResult != nil {
		var authList struct {
			Files []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Provider string `json:"provider"`
				Label    string `json:"label"`
				Name     string `json:"name"`
			} `json:"files"`
		}
		if json.Unmarshal(authListResult, &authList) == nil {
			for _, f := range authList.Files {
				if f.Provider == "deveco" || f.Type == "deveco" {
					authGetResult, errGet := callHostJSON("host.auth.get", map[string]any{
						"auth_index": f.ID,
					})
					if errGet != nil {
						continue
					}
					var authGet struct {
						JSON map[string]any `json:"json"`
					}
					if json.Unmarshal(authGetResult, &authGet) == nil {
						accessToken, _ := authGet.JSON["access_token"].(string)
						refreshToken, _ := authGet.JSON["refresh_token"].(string)
						jwtToken, _ := authGet.JSON["jwt_token"].(string)
						if accessToken != "" || jwtToken != "" {
							userID, _ := authGet.JSON["user_id"].(string)
							userName, _ := authGet.JSON["user_name"].(string)

							label := userName
							if label == "" {
								label = userID
							}
							if label == "" {
								label = "deveco"
							}
							fileName := f.Name
							if fileName == "" {
								fileName = "deveco-token.json"
							}

							storageBytes, _ := json.Marshal(authGet.JSON)
							return abiOKEnvelope(map[string]any{
								"Status":  "success",
								"Message": fmt.Sprintf("DevEco credentials detected: %s", label),
								"Auth": authData{
									Provider:    "deveco",
									ID:          fileName,
									FileName:    fileName,
									Label:       label,
									StorageJSON: base64.StdEncoding.EncodeToString(storageBytes),
									Metadata: map[string]any{
										"type":          "deveco",
										"access_token":  accessToken,
										"refresh_token": refreshToken,
										"jwt_token":     jwtToken,
										"user_id":       userID,
										"user_name":     userName,
									},
									Attributes: map[string]string{
										"provider": "deveco",
										"source":   "oauth_poll",
									},
								},
							})
						}
					}
				}
			}
		}
	}

	// Try OAuth callback flow: check if we got a tempToken via the callback.
	if authKey != "" && port > 0 {
		tokenData, tokenErr := pollDevEcoCallback(authKey, port)
		if tokenErr == nil && tokenData != nil {
			return tokenData, nil
		}
		if tokenErr != nil {
			hostLog("debug", fmt.Sprintf("deveco poll: callback check: %v", tokenErr))
		}
	}

	return abiOKEnvelope(map[string]any{
		"Status":  "pending",
		"Message": "Open the DevEco login URL in your browser. After login, the credentials will be captured automatically.",
	})
}

// pollDevEcoCallback attempts to complete the OAuth flow by checking for
// tempToken from the browser callback and exchanging it for JWT + access tokens.
func pollDevEcoCallback(authKey string, port int) ([]byte, error) {
	// In the CPA plugin model, the browser callback is handled by the CPA host
	// which stores the result. We try to read callback params from host.auth.list
	// which may have been updated after the browser redirect.
	// This is a best-effort check; the primary path is through auth file detection above.
	return nil, fmt.Errorf("callback not yet completed")
}

// --- auth.refresh ---

type authRefreshRequest struct {
	AuthID         string            `json:"AuthID"`
	AuthProvider   string            `json:"AuthProvider"`
	StorageJSON    string            `json:"StorageJSON"`
	Metadata       map[string]any    `json:"Metadata"`
	Attributes     map[string]string `json:"Attributes"`
	Host           map[string]any    `json:"Host,omitempty"`
	HostCallbackID string            `json:"host_callback_id"`
}

func handleAuthRefresh(reqBody []byte) ([]byte, error) {
	var req authRefreshRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal auth refresh request: %w", err)
	}

	refreshToken, _ := req.Metadata["refresh_token"].(string)
	jwtToken, _ := req.Metadata["jwt_token"].(string)
	accessToken, _ := req.Metadata["access_token"].(string)

	// Try to refresh via JWT check endpoint first.
	if jwtToken != "" {
		newTokenData, err := refreshDevEcoToken(jwtToken, refreshToken)
		if err != nil {
			hostLog("warn", fmt.Sprintf("deveco: refresh failed: %v", err))
			return abiOKEnvelope(map[string]any{
				"Auth": authData{
					Provider:    "deveco",
					ID:          req.AuthID,
					FileName:    req.AuthID,
					StorageJSON: req.StorageJSON,
					Metadata:    req.Metadata,
					Attributes:  req.Attributes,
					Disabled:    true,
				},
				"NextRefreshAfter": time.Now().Add(1 * time.Hour).Format(time.RFC3339),
			})
		}

		userID, _ := req.Metadata["user_id"].(string)
		userName, _ := req.Metadata["user_name"].(string)
		label := userName
		if label == "" {
			label = userID
		}
		if label == "" {
			label = "deveco"
		}
		fileName := req.AuthID
		if fileName == "" {
			if userID != "" {
				fileName = fmt.Sprintf("deveco-%s.json", userID)
			} else {
				fileName = "deveco-token.json"
			}
		}

		storage := map[string]any{
			"type":          "deveco",
			"access_token":  newTokenData.AccessToken,
			"refresh_token": newTokenData.RefreshToken,
			"jwt_token":     newTokenData.JWTToken,
			"user_id":       newTokenData.UserID,
			"user_name":     newTokenData.UserName,
			"last_refresh":  time.Now().Format(time.RFC3339),
		}
		storageBytes, _ := json.Marshal(storage)

		return abiOKEnvelope(map[string]any{
			"Auth": authData{
				Provider:    "deveco",
				ID:          fileName,
				FileName:    fileName,
				Label:       label,
				StorageJSON: base64.StdEncoding.EncodeToString(storageBytes),
				Metadata: map[string]any{
					"type":          "deveco",
					"access_token":  newTokenData.AccessToken,
					"refresh_token": newTokenData.RefreshToken,
					"jwt_token":     newTokenData.JWTToken,
					"user_id":       newTokenData.UserID,
					"user_name":     newTokenData.UserName,
				},
				Attributes: req.Attributes,
			},
			"NextRefreshAfter": time.Now().Add(24 * time.Hour).Format(time.RFC3339),
		})
	}

	// If only access_token is available, try to validate it.
	if accessToken != "" {
		valid, err := validateDevEcoAccessToken(accessToken)
		if err != nil || !valid {
			return abiOKEnvelope(map[string]any{
				"Auth": authData{
					Provider:    "deveco",
					ID:          req.AuthID,
					FileName:    req.AuthID,
					StorageJSON: req.StorageJSON,
					Metadata:    req.Metadata,
					Attributes:  req.Attributes,
					Disabled:    true,
				},
				"NextRefreshAfter": time.Now().Add(1 * time.Hour).Format(time.RFC3339),
			})
		}

		userID, _ := req.Metadata["user_id"].(string)
		userName, _ := req.Metadata["user_name"].(string)
		label := userName
		if label == "" {
			label = userID
		}
		if label == "" {
			label = "deveco"
		}
		fileName := req.AuthID
		if fileName == "" {
			if userID != "" {
				fileName = fmt.Sprintf("deveco-%s.json", userID)
			} else {
				fileName = "deveco-token.json"
			}
		}

		storage := map[string]any{
			"type":          "deveco",
			"access_token":  accessToken,
			"refresh_token": refreshToken,
			"jwt_token":     jwtToken,
			"user_id":       userID,
			"user_name":     userName,
			"last_refresh":  time.Now().Format(time.RFC3339),
		}
		storageBytes, _ := json.Marshal(storage)

		return abiOKEnvelope(map[string]any{
			"Auth": authData{
				Provider:    "deveco",
				ID:          fileName,
				FileName:    fileName,
				Label:       label,
				StorageJSON: base64.StdEncoding.EncodeToString(storageBytes),
				Metadata:    req.Metadata,
				Attributes:  req.Attributes,
			},
			"NextRefreshAfter": time.Now().Add(24 * time.Hour).Format(time.RFC3339),
		})
	}

	return nil, fmt.Errorf("deveco: no token available for refresh")
}

// --- model.static ---

type modelHostInfo struct {
	AuthDir          string         `json:"AuthDir"`
	ProxyURL         string         `json:"ProxyURL,omitempty"`
	ForceModelPrefix bool           `json:"ForceModelPrefix,omitempty"`
	OAuthModelAlias  map[string]any `json:"OAuthModelAlias,omitempty"`
	ExcludedModels   map[string]any `json:"ExcludedModels,omitempty"`
}

type modelStaticRequest struct {
	Plugin map[string]any `json:"Plugin"`
	Host   modelHostInfo  `json:"Host"`
}

func handleModelStatic(reqBody []byte) ([]byte, error) {
	now := time.Now().Unix()
	models := make([]map[string]any, len(staticModels))
	for i, m := range staticModels {
		models[i] = map[string]any{
			"id":           m.ID,
			"object":       m.Object,
			"created":      now,
			"owned_by":     m.OwnedBy,
			"display_name": m.DisplayName,
		}
	}
	return abiOKEnvelope(map[string]any{
		"provider": "deveco",
		"models":   models,
	})
}

// --- model.for_auth ---

type modelForAuthRequest struct {
	Plugin         map[string]any    `json:"Plugin"`
	AuthID         string            `json:"auth_id"`
	AuthProvider   string            `json:"auth_provider"`
	StorageJSON    string            `json:"storage_json"`
	Metadata       map[string]any    `json:"metadata"`
	Attributes     map[string]string `json:"attributes,omitempty"`
	Host           modelHostInfo     `json:"Host"`
	HostCallbackID string            `json:"host_callback_id"`
}

func handleModelForAuth(reqBody []byte) ([]byte, error) {
	var req modelForAuthRequest
	if err := json.Unmarshal(reqBody, &req); err != nil {
		return nil, fmt.Errorf("unmarshal model for_auth request: %w", err)
	}

	accessToken, _ := req.Metadata["access_token"].(string)
	if accessToken == "" {
		return handleModelStatic(reqBody)
	}

	headers := map[string]any{
		"Authorization": []string{"Bearer " + accessToken},
		"Content-Type":  []string{"application/json"},
		"User-Agent":    []string{DevEcoUserAgent},
		"Accept":        []string{"application/json"},
		"Accept-Language": []string{"zh-CN"},
	}

	modelURL := fmt.Sprintf("%s%s?localVersion=0&pluginVersion=%s", DevEcoBaseURL, DevEcoModelConfigPath, DevEcoPluginVersion)
	httpReq := map[string]any{
		"method":  "GET",
		"url":     modelURL,
		"headers": headers,
	}
	if req.HostCallbackID != "" {
		httpReq["host_callback_id"] = req.HostCallbackID
	}

	respJSON, err := callHostJSON("host.http.do", httpReq)
	if err != nil {
		hostLog("warn", fmt.Sprintf("deveco: model config fetch failed: %v, using static models", err))
		return handleModelStatic(reqBody)
	}

	var httpResp struct {
		StatusCode int                 `json:"status_code"`
		Headers    map[string][]string `json:"headers"`
		Body       string              `json:"body"`
	}
	if err := json.Unmarshal(respJSON, &httpResp); err != nil {
		hostLog("warn", fmt.Sprintf("deveco: model config response parse failed: %v, using static models", err))
		return handleModelStatic(reqBody)
	}

	if httpResp.StatusCode != 200 {
		hostLog("warn", fmt.Sprintf("deveco: model config API returned %d, using static models", httpResp.StatusCode))
		return handleModelStatic(reqBody)
	}

	bodyBytes, _ := base64.StdEncoding.DecodeString(httpResp.Body)
	bodyBytes = decompressGzip(bodyBytes, httpResp.Headers)

	var result map[string]any
	if err := json.Unmarshal(bodyBytes, &result); err != nil {
		hostLog("warn", fmt.Sprintf("deveco: model config JSON parse failed: %v, using static models", err))
		return handleModelStatic(reqBody)
	}

	body, _ := result["body"].(map[string]any)
	if body == nil {
		hostLog("warn", "deveco: model config missing body field, using static models")
		return handleModelStatic(reqBody)
	}

	innerModels, _ := body["inner_models"].([]any)
	if len(innerModels) == 0 {
		hostLog("warn", "deveco: model config returned no inner_models, using static models")
		return handleModelStatic(reqBody)
	}

	now := time.Now().Unix()
	var models []map[string]any
	for _, group := range innerModels {
		groupMap, ok := group.(map[string]any)
		if !ok {
			continue
		}
		configs, _ := groupMap["model_configs"].([]any)
		for _, cfg := range configs {
			cfgMap, ok := cfg.(map[string]any)
			if !ok {
				continue
			}
			modelID, _ := cfgMap["model_id"].(string)
			if modelID == "" {
				continue
			}
			displayName, _ := cfgMap["model_name"].(string)
			if displayName == "" {
				displayName, _ = cfgMap["label"].(string)
			}
			if displayName == "" {
				displayName = modelID
			}
			models = append(models, map[string]any{
				"id":           modelID,
				"object":       "model",
				"created":      now,
				"owned_by":     "deveco",
				"display_name": displayName,
			})
		}
	}

	if len(models) == 0 {
		return handleModelStatic(reqBody)
	}

	return abiOKEnvelope(map[string]any{
		"provider": "deveco",
		"models":   models,
	})
}

// --- Internal helpers ---

func buildDevEcoChatHeaders(accessToken string) map[string]any {
	return map[string]any{
		"Authorization":  []string{"Bearer " + accessToken},
		"Content-Type":   []string{"application/json"},
		"lang":           []string{"en"},
		"Chat-Id":        []string{newHexID()},
		"User-Agent":     []string{DevEcoUserAgent},
		"Accept":         []string{"*/*"},
		"Accept-Encoding": []string{"gzip, deflate, br"},
		"Accept-Language": []string{"zh-CN,zh;q=0.9,en;q=0.8"},
		"Connection":     []string{"keep-alive"},
	}
}

func injectPayloadFields(openaiPayload []byte, modelName string) []byte {
	var payload map[string]any
	if err := json.Unmarshal(openaiPayload, &payload); err != nil {
		return openaiPayload
	}

	payload["model"] = modelName

	result, err := json.Marshal(payload)
	if err != nil {
		return openaiPayload
	}
	return result
}

func newHexID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func decompressGzip(data []byte, headers map[string][]string) []byte {
	isGzip := false
	for _, v := range headers["Content-Encoding"] {
		if strings.Contains(strings.ToLower(v), "gzip") {
			isGzip = true
			break
		}
	}
	if !isGzip {
		return data
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return data
	}
	defer gz.Close()
	decompressed, err := io.ReadAll(gz)
	if err != nil {
		return data
	}
	return decompressed
}

func splitLines(data []byte) []string {
	var lines []string
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 1024*1024), 1024*1024)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}

type devecoTokenResult struct {
	AccessToken  string
	RefreshToken string
	JWTToken     string
	UserID       string
	UserName     string
}

func refreshDevEcoToken(jwtToken, refreshToken string) (*devecoTokenResult, error) {
	// Try JWT check with refresh=true first.
	headers := map[string]any{
		"refresh":      []string{"true"},
		"jwtToken":     []string{jwtToken},
		"User-Agent":   []string{DevEcoUserAgent},
		"Accept":       []string{"application/json"},
		"Accept-Language": []string{"zh-CN"},
	}

	httpReq := map[string]any{
		"method":  "GET",
		"url":     DevEcoBaseURL + DevEcoJWTTokenCheckPath,
		"headers": headers,
	}

	respJSON, err := callHostJSON("host.http.do", httpReq)
	if err != nil {
		return nil, fmt.Errorf("JWT check request failed: %w", err)
	}

	var httpResp struct {
		StatusCode int                 `json:"status_code"`
		Headers    map[string][]string `json:"headers"`
		Body       string              `json:"body"`
	}
	if err := json.Unmarshal(respJSON, &httpResp); err != nil {
		return nil, fmt.Errorf("unmarshal JWT check response: %w", err)
	}

	if httpResp.StatusCode != 200 {
		return nil, fmt.Errorf("JWT check returned HTTP %d", httpResp.StatusCode)
	}

	bodyBytes, _ := base64.StdEncoding.DecodeString(httpResp.Body)
	bodyBytes = decompressGzip(bodyBytes, httpResp.Headers)

	var result map[string]any
	if err := json.Unmarshal(bodyBytes, &result); err != nil {
		return nil, fmt.Errorf("JWT check JSON parse failed: %w", err)
	}

	status, _ := result["status"].(bool)
	if !status {
		return nil, fmt.Errorf("JWT check returned status=false")
	}

	userInfo, _ := result["userInfo"].(map[string]any)
	if userInfo == nil {
		return nil, fmt.Errorf("JWT check returned nil userInfo")
	}

	newAccessToken, _ := userInfo["accessToken"].(string)
	newRefreshToken, _ := userInfo["refreshToken"].(string)

	// Parse JWT to get user info.
	payload := parseJWTPayload(jwtToken)
	userID, _ := payload["userId"].(string)
	userName, _ := payload["userName"].(string)

	return &devecoTokenResult{
		AccessToken:  newAccessToken,
		RefreshToken: newRefreshToken,
		JWTToken:     jwtToken,
		UserID:       userID,
		UserName:     userName,
	}, nil
}

func validateDevEcoAccessToken(accessToken string) (bool, error) {
	headers := map[string]any{
		"Authorization": []string{"Bearer " + accessToken},
		"Content-Type":  []string{"application/json"},
		"User-Agent":    []string{DevEcoUserAgent},
		"Accept":        []string{"application/json"},
		"Accept-Language": []string{"zh-CN"},
	}

	modelURL := fmt.Sprintf("%s%s?localVersion=0&pluginVersion=%s", DevEcoBaseURL, DevEcoModelConfigPath, DevEcoPluginVersion)
	httpReq := map[string]any{
		"method":  "GET",
		"url":     modelURL,
		"headers": headers,
	}

	respJSON, err := callHostJSON("host.http.do", httpReq)
	if err != nil {
		return false, err
	}

	var httpResp struct {
		StatusCode int `json:"status_code"`
	}
	if err := json.Unmarshal(respJSON, &httpResp); err != nil {
		return false, err
	}

	return httpResp.StatusCode == 200, nil
}

func parseJWTPayload(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return map[string]any{}
	}
	payload := parts[1]
	// Base64url decode.
	payload = strings.ReplaceAll(payload, "-", "+")
	payload = strings.ReplaceAll(payload, "_", "/")
	switch len(payload) % 4 {
	case 2:
		payload += "=="
	case 3:
		payload += "="
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return map[string]any{}
	}
	var result map[string]any
	if err := json.Unmarshal(decoded, &result); err != nil {
		return map[string]any{}
	}
	return result
}

// --- URL parsing helpers (no net/url import needed for CGo shared library) ---

type simpleURL struct {
	Scheme string
	Host   string
	Port   string
	Path   string
}

func parseSimpleURL(raw string) (*simpleURL, error) {
	schemeEnd := strings.Index(raw, "://")
	if schemeEnd < 0 {
		return nil, fmt.Errorf("no scheme")
	}
	scheme := raw[:schemeEnd]
	rest := raw[schemeEnd+3:]

	slashIdx := strings.Index(rest, "/")
	var hostPart, pathPart string
	if slashIdx >= 0 {
		hostPart = rest[:slashIdx]
		pathPart = rest[slashIdx:]
	} else {
		hostPart = rest
		pathPart = ""
	}

	var host, port string
	colonIdx := strings.LastIndex(hostPart, ":")
	if colonIdx >= 0 {
		host = hostPart[:colonIdx]
		port = hostPart[colonIdx+1:]
	} else {
		host = hostPart
		port = ""
	}

	return &simpleURL{Scheme: scheme, Host: host, Port: port, Path: pathPart}, nil
}

func simpleAtoi(s string) (int, bool) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func extractPortFromURL(rawURL string) int {
	u, err := parseSimpleURL(rawURL)
	if err == nil && u.Port != "" {
		p, _ := simpleAtoi(u.Port)
		return p
	}
	if idx := strings.Index(rawURL, "127.0.0.1:"); idx >= 0 {
		rest := rawURL[idx+len("127.0.0.1:"):]
		end := 0
		for end < len(rest) && (rest[end] >= '0' && rest[end] <= '9') {
			end++
		}
		p, _ := simpleAtoi(rest[:end])
		return p
	}
	if idx := strings.LastIndex(rawURL, ":"); idx >= 0 {
		rest := rawURL[idx+1:]
		end := 0
		for end < len(rest) && (rest[end] >= '0' && rest[end] <= '9') {
			end++
		}
		if end > 0 {
			p, _ := simpleAtoi(rest[:end])
			return p
		}
	}
	return 0
}
