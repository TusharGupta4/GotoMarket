package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type kvSettings map[string]string

func (m kvSettings) Get(_ context.Context, key, def string) (string, error) {
	if v, ok := m[key]; ok && v != "" {
		return v, nil
	}
	return def, nil
}

func newMockOpenAIServer(t *testing.T, captureModel *string, captureAuth *string, replyJSON string, status int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if captureAuth != nil {
			*captureAuth = r.Header.Get("Authorization")
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(body, &req)
		if captureModel != nil {
			*captureModel = req.Model
		}
		if status >= 400 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limit"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": replyJSON}},
			},
		})
	}))
}

func TestDefaultProviderRoutingAndModelSelection(t *testing.T) {
	ctx := context.Background()

	var geminiModel, geminiAuth string
	geminiSrv := newMockOpenAIServer(t, &geminiModel, &geminiAuth, `{"ok":"gemini"}`, 200)
	defer geminiSrv.Close()

	var groqModel, groqAuth string
	groqSrv := newMockOpenAIServer(t, &groqModel, &groqAuth, `{"ok":"groq"}`, 200)
	defer groqSrv.Close()

	var orModel, orAuth string
	orSrv := newMockOpenAIServer(t, &orModel, &orAuth, `{"ok":"openrouter"}`, 200)
	defer orSrv.Close()

	baseCfg := kvSettings{
		"GOOGLE_AI_API_KEY":  "secret-gemini-key",
		"GOOGLE_AI_BASE_URL": geminiSrv.URL,
		"GOOGLE_AI_MODEL":    "gemini-2.5-flash",
		"GROQ_API_KEY":       "secret-groq-key",
		"GROQ_BASE_URL":      groqSrv.URL,
		"GROQ_MODEL":         "llama-3.3-70b-versatile",
		"OPENROUTER_API_KEY": "secret-or-key",
		"OPENROUTER_BASE_URL": orSrv.URL,
		"OPENROUTER_MODEL":   "openrouter/auto",
	}

	// 1. Google AI Studio as default
	baseCfg["LLM_DEFAULT_PROVIDER"] = "google_ai"
	c1 := New(Options{Settings: baseCfg, HTTP: geminiSrv.Client()})
	out1, err := c1.ExtractJSON(ctx, "hi", "", 200)
	if err != nil || out1["ok"] != "gemini" || geminiModel != "gemini-2.5-flash" || geminiAuth != "Bearer secret-gemini-key" {
		t.Fatalf("google_ai routing mismatch: err=%v out=%v model=%q auth=%q", err, out1, geminiModel, geminiAuth)
	}

	// 2. Switch default to Groq without code changes
	baseCfg["LLM_DEFAULT_PROVIDER"] = "groq"
	c2 := New(Options{Settings: baseCfg, HTTP: groqSrv.Client()})
	out2, err := c2.ExtractJSON(ctx, "hi", "", 200)
	if err != nil || out2["ok"] != "groq" || groqModel != "llama-3.3-70b-versatile" || groqAuth != "Bearer secret-groq-key" {
		t.Fatalf("groq routing mismatch: err=%v out=%v model=%q auth=%q", err, out2, groqModel, groqAuth)
	}

	// 3. Switch default to OpenRouter without code changes
	baseCfg["LLM_DEFAULT_PROVIDER"] = "openrouter"
	c3 := New(Options{Settings: baseCfg, HTTP: orSrv.Client()})
	out3, err := c3.ExtractJSON(ctx, "hi", "", 200)
	if err != nil || out3["ok"] != "openrouter" || orModel != "openrouter/auto" || orAuth != "Bearer secret-or-key" {
		t.Fatalf("openrouter routing mismatch: err=%v out=%v model=%q auth=%q", err, out3, orModel, orAuth)
	}
}

func TestUnknownDefaultAndExplicitSanitizedFallbackLogging(t *testing.T) {
	ctx := context.Background()
	var groqModel string
	groqSrv := newMockOpenAIServer(t, &groqModel, nil, `{"ok":"fallback_groq"}`, 200)
	defer groqSrv.Close()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	// Unknown default provider logs warning without leaking secrets and falls back explicitly.
	cfgUnknown := kvSettings{
		"LLM_DEFAULT_PROVIDER": "unsupported_provider_xyz",
		"GROQ_API_KEY":         "secret-groq-key-do-not-log",
		"GROQ_BASE_URL":        groqSrv.URL,
		"GROQ_MODEL":           "llama-3.3-70b-versatile",
	}
	c := New(Options{Settings: cfgUnknown, HTTP: groqSrv.Client(), Log: logger})
	out, err := c.ExtractJSON(ctx, "hi", "", 200)
	if err != nil || out["ok"] != "fallback_groq" {
		t.Fatalf("expected fallback to groq, got err=%v out=%v", err, out)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "configured default provider unavailable or unsupported") {
		t.Fatalf("expected sanitized default-provider warning log, got %q", logs)
	}
	if strings.Contains(logs, "secret-groq-key-do-not-log") {
		t.Fatalf("API key leaked into logs: %q", logs)
	}

	// Primary 400/500 fails over to next provider with sanitized log.
	failSrv := newMockOpenAIServer(t, nil, nil, "", 500)
	defer failSrv.Close()
	logBuf.Reset()
	cfgFail := kvSettings{
		"LLM_DEFAULT_PROVIDER": "google_ai",
		"GOOGLE_AI_API_KEY":    "secret-gemini-do-not-log",
		"GOOGLE_AI_BASE_URL":   failSrv.URL,
		"GROQ_API_KEY":         "secret-groq-do-not-log",
		"GROQ_BASE_URL":        groqSrv.URL,
	}
	cFail := New(Options{Settings: cfgFail, HTTP: groqSrv.Client(), Log: logger})
	out2, err := cFail.ExtractJSON(ctx, "hi", "", 200)
	if err != nil || out2["ok"] != "fallback_groq" {
		t.Fatalf("expected failover from failing google_ai to groq, got err=%v out=%v", err, out2)
	}
	logs2 := logBuf.String()
	if !strings.Contains(logs2, "provider failed, failing over") || strings.Contains(logs2, "secret-") {
		t.Fatalf("unexpected failover log: %q", logs2)
	}
}
