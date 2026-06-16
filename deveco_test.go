package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestSimpleAtoi(t *testing.T) {
	tests := []struct {
		input   string
		wantVal int
		wantOK  bool
	}{
		{"0", 0, true},
		{"123", 123, true},
		{"8317", 8317, true},
		{"", 0, true},
		{"12a3", 0, false},
		{" 123", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			val, ok := simpleAtoi(tt.input)
			if val != tt.wantVal || ok != tt.wantOK {
				t.Errorf("simpleAtoi(%q) = (%d, %v), want (%d, %v)", tt.input, val, ok, tt.wantVal, tt.wantOK)
			}
		})
	}
}

func TestParseSimpleURL(t *testing.T) {
	tests := []struct {
		raw     string
		scheme  string
		host    string
		port    string
		path    string
		wantErr bool
	}{
		{"http://127.0.0.1:8317/callback", "http", "127.0.0.1", "8317", "/callback", false},
		{"https://example.com/path", "https", "example.com", "", "/path", false},
		{"https://example.com", "https", "example.com", "", "", false},
		{"no-scheme", "", "", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			u, err := parseSimpleURL(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parseSimpleURL() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if u.Scheme != tt.scheme || u.Host != tt.host || u.Port != tt.port || u.Path != tt.path {
				t.Errorf("parseSimpleURL() = {%s, %s, %s, %s}, want {%s, %s, %s, %s}",
					u.Scheme, u.Host, u.Port, u.Path,
					tt.scheme, tt.host, tt.port, tt.path)
			}
		})
	}
}

func TestExtractPortFromURL(t *testing.T) {
	tests := []struct {
		raw  string
		want int
	}{
		{"http://127.0.0.1:8317/callback", 8317},
		{"http://localhost:9999/", 9999},
		{"https://example.com/path", 0},
		{"", 0},
		{"127.0.0.1:4321/foo", 4321},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			if got := extractPortFromURL(tt.raw); got != tt.want {
				t.Errorf("extractPortFromURL(%q) = %d, want %d", tt.raw, got, tt.want)
			}
		})
	}
}

func TestDecompressGzip(t *testing.T) {
	t.Run("gzip content", func(t *testing.T) {
		original := []byte("hello gzip world")
		var buf bytes.Buffer
		gw := gzip.NewWriter(&buf)
		gw.Write(original)
		gw.Close()

		headers := map[string][]string{"Content-Encoding": {"gzip"}}
		result := decompressGzip(buf.Bytes(), headers)
		if !bytes.Equal(result, original) {
			t.Errorf("decompressGzip() = %q, want %q", result, original)
		}
	})

	t.Run("non-gzip passthrough", func(t *testing.T) {
		data := []byte("plain text")
		headers := map[string][]string{"Content-Encoding": {"identity"}}
		result := decompressGzip(data, headers)
		if !bytes.Equal(result, data) {
			t.Errorf("decompressGzip() = %q, want %q", result, data)
		}
	})

	t.Run("no encoding header passthrough", func(t *testing.T) {
		data := []byte("plain text")
		result := decompressGzip(data, nil)
		if !bytes.Equal(result, data) {
			t.Errorf("decompressGzip() = %q, want %q", result, data)
		}
	})

	t.Run("invalid gzip data passthrough", func(t *testing.T) {
		data := []byte("not actually gzip")
		headers := map[string][]string{"Content-Encoding": {"gzip"}}
		result := decompressGzip(data, headers)
		if !bytes.Equal(result, data) {
			t.Errorf("decompressGzip() on invalid data = %q, want original %q", result, data)
		}
	})
}

func TestSplitLines(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{"single line", "hello\n", []string{"hello"}},
		{"multiple lines", "line1\nline2\nline3\n", []string{"line1", "line2", "line3"}},
		{"empty input", "", nil},
		{"CRLF", "line1\r\nline2\r\n", []string{"line1", "line2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := splitLines([]byte(tt.input))
			if len(got) != len(tt.want) {
				t.Fatalf("splitLines() got %d lines, want %d", len(got), len(tt.want))
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("line[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestInjectPayloadFields(t *testing.T) {
	t.Run("sets model field", func(t *testing.T) {
		input := map[string]any{"messages": []any{"hello"}}
		inputJSON, _ := json.Marshal(input)

		result := injectPayloadFields(inputJSON, "GLM-5.1")

		var out map[string]any
		if err := json.Unmarshal(result, &out); err != nil {
			t.Fatalf("unmarshal result: %v", err)
		}

		if out["model"] != "GLM-5.1" {
			t.Errorf("model = %v, want GLM-5.1", out["model"])
		}
	})

	t.Run("invalid JSON passthrough", func(t *testing.T) {
		bad := []byte("{not valid json")
		result := injectPayloadFields(bad, "GLM-5.1")
		if !bytes.Equal(result, bad) {
			t.Error("invalid JSON should be returned unchanged")
		}
	})
}

func TestBuildDevEcoChatHeaders(t *testing.T) {
	headers := buildDevEcoChatHeaders("test-access-token")

	auth, _ := headers["Authorization"].([]string)
	if len(auth) == 0 || auth[0] != "Bearer test-access-token" {
		t.Errorf("Authorization header = %v, want [Bearer test-access-token]", auth)
	}

	requiredHeaders := []string{"Content-Type", "User-Agent", "Accept", "Accept-Encoding", "Connection", "Chat-Id"}
	for _, h := range requiredHeaders {
		if _, ok := headers[h]; !ok {
			t.Errorf("missing required header %q", h)
		}
	}
}

func TestHandleAuthParse(t *testing.T) {
	t.Run("valid deveco auth file", func(t *testing.T) {
		raw := map[string]any{
			"type":          "deveco",
			"access_token":  "test-access",
			"refresh_token": "test-refresh",
			"jwt_token":     "test.jwt.token",
			"user_id":       "user1",
			"user_name":     "TestUser",
		}
		rawJSON, _ := json.Marshal(raw)

		req := authParseRequest{
			Provider: "deveco",
			FileName: "deveco-user1.json",
			RawJSON:  base64.StdEncoding.EncodeToString(rawJSON),
		}
		reqBody, _ := json.Marshal(req)

		result, err := handleAuthParse(reqBody)
		if err != nil {
			t.Fatalf("handleAuthParse() error = %v", err)
		}

		var env abiEnvelope
		json.Unmarshal(result, &env)
		if !env.OK {
			t.Fatalf("expected OK response, got error: %v", env.Error)
		}

		var body map[string]any
		json.Unmarshal(env.Result, &body)

		handled, _ := body["Handled"].(bool)
		if !handled {
			t.Error("expected Handled=true")
		}
	})

	t.Run("non-deveco type returns Handled=false", func(t *testing.T) {
		raw := map[string]any{"type": "other", "access_token": "key"}
		rawJSON, _ := json.Marshal(raw)

		req := authParseRequest{
			RawJSON: base64.StdEncoding.EncodeToString(rawJSON),
		}
		reqBody, _ := json.Marshal(req)

		result, _ := handleAuthParse(reqBody)

		var env abiEnvelope
		json.Unmarshal(result, &env)

		var body map[string]any
		json.Unmarshal(env.Result, &body)

		handled, _ := body["Handled"].(bool)
		if handled {
			t.Error("expected Handled=false for non-deveco type")
		}
	})

	t.Run("missing tokens returns Handled=false", func(t *testing.T) {
		raw := map[string]any{"type": "deveco"}
		rawJSON, _ := json.Marshal(raw)

		req := authParseRequest{
			RawJSON: base64.StdEncoding.EncodeToString(rawJSON),
		}
		reqBody, _ := json.Marshal(req)

		result, _ := handleAuthParse(reqBody)

		var env abiEnvelope
		json.Unmarshal(result, &env)

		var body map[string]any
		json.Unmarshal(env.Result, &body)

		handled, _ := body["Handled"].(bool)
		if handled {
			t.Error("expected Handled=false when no tokens present")
		}
	})

	t.Run("invalid base64 returns parse_error", func(t *testing.T) {
		req := authParseRequest{RawJSON: "not-base64!!!"}
		reqBody, _ := json.Marshal(req)

		result, _ := handleAuthParse(reqBody)

		var env abiEnvelope
		json.Unmarshal(result, &env)
		if env.OK {
			t.Error("expected error for invalid base64")
		}
		if env.Error.Code != "parse_error" {
			t.Errorf("error code = %q, want parse_error", env.Error.Code)
		}
	})
}

func TestABIRegistrationSerializesCorrectFieldNames(t *testing.T) {
	raw, err := handleRegister(nil)
	if err != nil {
		t.Fatalf("handleRegister() error = %v", err)
	}

	var env abiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("json.Unmarshal(envelope) error = %v", err)
	}
	if !env.OK {
		t.Fatalf("expected OK, got error: %v", env.Error)
	}

	var result struct {
		SchemaVersion uint32             `json:"schema_version"`
		Metadata      map[string]any     `json:"metadata"`
		Capabilities  map[string]any     `json:"capabilities"`
	}
	if err := json.Unmarshal(env.Result, &result); err != nil {
		t.Fatalf("json.Unmarshal(result) error = %v", err)
	}

	if result.SchemaVersion == 0 {
		t.Error("schema_version is 0, expected non-zero")
	}

	for _, key := range []string{"Name", "Version", "Author", "GitHubRepository"} {
		if _, ok := result.Metadata[key]; !ok {
			t.Errorf("metadata missing key %q, got keys: %v", key, mapKeys(result.Metadata))
		}
	}

	name, _ := result.Metadata["Name"].(string)
	if name != "deveco" {
		t.Errorf("metadata.Name = %q, want deveco", name)
	}

	for _, key := range []string{"executor", "auth_provider", "model_provider"} {
		val, ok := result.Capabilities[key]
		if !ok {
			t.Errorf("capabilities missing key %q, got keys: %v", key, mapKeys(result.Capabilities))
			continue
		}
		if val != true {
			t.Errorf("capabilities[%q] = %v, want true", key, val)
		}
	}
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

func TestHandleModelStatic(t *testing.T) {
	result, err := handleModelStatic(nil)
	if err != nil {
		t.Fatalf("handleModelStatic() error = %v", err)
	}

	var env abiEnvelope
	json.Unmarshal(result, &env)
	if !env.OK {
		t.Fatalf("expected OK, got error: %v", env.Error)
	}

	var body map[string]any
	json.Unmarshal(env.Result, &body)

	if body["provider"] != "deveco" {
		t.Errorf("provider = %v, want deveco", body["provider"])
	}
	models, _ := body["models"].([]any)
	if len(models) != len(staticModels) {
		t.Errorf("got %d models, want %d", len(models), len(staticModels))
	}

	// Verify at least GLM-5.1 and deepseek-v3.2 are in the static list.
	modelIDs := make(map[string]bool)
	for _, m := range models {
		mMap, _ := m.(map[string]any)
		if id, ok := mMap["id"].(string); ok {
			modelIDs[id] = true
		}
	}
	for _, expected := range []string{"GLM-5.1", "deepseek-v3.2", "Qwen2.5-VL-72B"} {
		if !modelIDs[expected] {
			t.Errorf("missing expected model %q in static list", expected)
		}
	}
}

func TestParseJWTPayload(t *testing.T) {
	t.Run("valid JWT", func(t *testing.T) {
		// Create a minimal JWT-like token.
		header := base64.RawStdEncoding.EncodeToString([]byte(`{"alg":"HS256"}`))
		payload := base64.RawStdEncoding.EncodeToString([]byte(`{"userId":"123","userName":"test"}`))
		token := header + "." + payload + ".signature"

		result := parseJWTPayload(token)
		if result["userId"] != "123" {
			t.Errorf("userId = %v, want 123", result["userId"])
		}
		if result["userName"] != "test" {
			t.Errorf("userName = %v, want test", result["userName"])
		}
	})

	t.Run("invalid JWT", func(t *testing.T) {
		result := parseJWTPayload("not-a-jwt")
		if len(result) != 0 {
			t.Errorf("expected empty map for invalid JWT, got %v", result)
		}
	})
}
