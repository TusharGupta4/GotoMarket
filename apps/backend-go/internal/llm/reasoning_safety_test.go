package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestOpenAINeverLeaksReasoningAsContent(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{
			name: "empty_string_content_with_reasoning",
			body: `{"choices":[{"message":{"content":"","reasoning":"We are given research notes about Postmark. The question asks for their primary product..."}}],"usage":{"prompt_tokens":100,"completion_tokens":200}}`,
		},
		{
			name: "null_content_with_reasoning",
			body: `{"choices":[{"message":{"content":null,"reasoning":"Internal chain of thought that must not leak"}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
		},
		{
			name: "whitespace_content_with_reasoning",
			body: `{"choices":[{"message":{"content":"   \n\t ","reasoning":"Thinking step 1, step 2..."}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
		},
		{
			name: "missing_content_with_reasoning_content",
			body: `{"choices":[{"message":{"reasoning_content":"Hidden reasoning_content field"}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
		},
		{
			name: "inline_think_only",
			body: `{"choices":[{"message":{"content":"<think>Let me analyze the question step by step...</think>   "}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
		},
		{
			name: "unclosed_inline_think",
			body: `{"choices":[{"message":{"content":"<think>Token budget exhausted mid-thought"}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
		},
		{
			name: "empty_choices",
			body: `{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":0}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := New(Options{
				Settings: mapSettings{
					"OPENROUTER_API_KEY":   "sk-test",
					"OPENROUTER_BASE_URL":  srv.URL,
					"OPENROUTER_MODEL":     "openrouter/free",
					"LLM_DEFAULT_PROVIDER": "openrouter",
				},
				HTTP: srv.Client(),
			})

			got, err := c.Complete(context.Background(), CompleteRequest{Prompt: "What is Postmark's primary product?", MaxTokens: 300})
			if got != "" {
				t.Fatalf("expected empty content, got %q (chain-of-thought leaked)", got)
			}
			if !errors.Is(err, ErrEmptyResponse) {
				t.Fatalf("expected ErrEmptyResponse, got %v", err)
			}
		})
	}
}

func TestOpenAIStripsInlineThinkAndSupportsStructuredContent(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "inline_think_before_answer",
			body: `{"choices":[{"message":{"content":"<think>Step 1: check notes.</think>\nPostmark is a transactional email delivery service."}}],"usage":{"prompt_tokens":10,"completion_tokens":20}}`,
			want: "Postmark is a transactional email delivery service.",
		},
		{
			name: "structured_content_parts",
			body: `{"choices":[{"message":{"content":[{"type":"text","text":"Linear is an issue tracking tool."}]}}],"usage":{"prompt_tokens":10,"completion_tokens":10}}`,
			want: "Linear is an issue tracking tool.",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			c := New(Options{
				Settings: mapSettings{
					"GROQ_API_KEY":         "sk-test",
					"GROQ_BASE_URL":        srv.URL,
					"LLM_DEFAULT_PROVIDER": "groq",
				},
				HTTP: srv.Client(),
			})

			got, err := c.Complete(context.Background(), CompleteRequest{Prompt: "Summarize", MaxTokens: 100})
			if err != nil {
				t.Fatalf("Complete error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("want %q, got %q", tc.want, got)
			}
		})
	}
}

func TestOpenAIFailsOverWhenFirstProviderReturnsOnlyReasoning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/openrouter/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"","reasoning":"We are given notes..."}}]}`))
		case "/groq/chat/completions":
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"Transactional email delivery"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Options{
		Settings: mapSettings{
			"OPENROUTER_API_KEY":   "sk-or",
			"OPENROUTER_BASE_URL":  srv.URL + "/openrouter",
			"GROQ_API_KEY":         "sk-gr",
			"GROQ_BASE_URL":        srv.URL + "/groq",
			"LLM_DEFAULT_PROVIDER": "openrouter",
		},
		HTTP: srv.Client(),
	})

	got, err := c.Complete(context.Background(), CompleteRequest{Prompt: "Primary product?", MaxTokens: 100})
	if err != nil {
		t.Fatalf("Complete error: %v", err)
	}
	if got != "Transactional email delivery" {
		t.Fatalf("want fallback answer, got %q", got)
	}
}

func TestCustomOpenAIRetryStillNeverLeaksReasoning(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		// Both first attempt and disable-thinking retry return empty content with reasoning.
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"","reasoning":"still thinking..."}}]}`))
	}))
	defer srv.Close()

	c := New(Options{
		Settings: mapSettings{
			"CUSTOM_OPENAI_BASE_URL": srv.URL,
			"CUSTOM_OPENAI_MODEL":    "qwen3-local",
			"LLM_DEFAULT_PROVIDER":   "custom_openai",
		},
		HTTP: srv.Client(),
	})

	got, err := c.Complete(context.Background(), CompleteRequest{Prompt: "Hi", MaxTokens: 50})
	if got != "" || !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("want empty + ErrEmptyResponse, got %q (err %v)", got, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 attempts (initial + disable-thinking retry), got %d", calls.Load())
	}
}

func TestSanitizeReasoningEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "orphan_closing_tag_discards_prefilled_reasoning",
			in:   "Step 1: analyze the prompt. Step 2: draft answer.\n</think>\nPostmark delivers transactional email.",
			want: "Postmark delivers transactional email.",
		},
		{
			name: "orphan_closing_tag_only_returns_empty",
			in:   "Internal thoughts only</think>",
			want: "",
		},
		{
			name: "nested_think_blocks",
			in:   "<think>outer <think>inner</think> still thinking</think>Final answer",
			want: "Final answer",
		},
		{
			name: "multiple_reasoning_blocks",
			in:   "<think>first</think>Part 1. <think>second</think>Part 2.",
			want: "Part 1. Part 2.",
		},
		{
			name: "whitespace_and_case_variants",
			in:   "<THINK >a</think >< think\n>b</ think >\n<Thinking>c</Thinking><thought >d</thought >Clean output",
			want: "Clean output",
		},
		{
			name: "unclosed_reasoning_block",
			in:   "Visible prefix<think>secret never closed",
			want: "Visible prefix",
		},
		{
			name: "unicode_turkish_I_before_and_inside_reasoning_no_panic",
			in:   "İstanbul <think>İçerik gizli</think> İstanbul",
			want: "İstanbul  İstanbul",
		},
		{
			name: "unicode_turkish_I_with_orphan_closing_tag",
			in:   "İçerik analiz ediliyor...</think>Final İstanbul answer",
			want: "Final İstanbul answer",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.TrimSpace(SanitizeReasoning(tc.in))
			if got != tc.want {
				t.Fatalf("SanitizeReasoning(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestStreamSanitizesReasoningIncludingOneByteChunksAndOrphanClose(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		reasoning   string
		wantContent string
	}{
		{
			name:        "orphan_closing_tag_one_byte_chunks",
			raw:         "Prefilled reasoning before close</think>Safe streamed answer",
			wantContent: "Safe streamed answer",
		},
		{
			name:        "nested_and_multiple_blocks_one_byte_chunks",
			raw:         "<think>outer <think>inner</think> tail</think>Hello <think >ws</think >world",
			wantContent: "Hello world",
		},
		{
			name:        "unicode_I_before_think_one_byte_chunks",
			raw:         "İstanbul <think>secret</think> ok",
			wantContent: "İstanbul  ok",
		},
		{
			name:        "reasoning_only_stream_emits_no_content",
			raw:         "<think>unclosed reasoning only",
			reasoning:   "extra delta.reasoning field",
			wantContent: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				if tc.reasoning != "" {
					b, _ := json.Marshal(map[string]any{
						"choices": []map[string]any{{"delta": map[string]any{"reasoning": tc.reasoning}}},
					})
					_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
				}
				// Stream rune-by-rune (1-byte ASCII boundaries) to exercise every tag split.
				for _, ch := range tc.raw {
					b, _ := json.Marshal(map[string]any{
						"choices": []map[string]any{{"delta": map[string]any{"content": string(ch)}}},
					})
					_, _ = w.Write([]byte("data: " + string(b) + "\n\n"))
				}
				_, _ = w.Write([]byte("data: [DONE]\n\n"))
			}))
			defer srv.Close()

			c := New(Options{Settings: mapSettings{}, HTTP: srv.Client()})
			var got strings.Builder
			for f := range c.Stream(context.Background(), StreamRequest{
				Messages: []any{map[string]string{"role": "user", "content": "hi"}},
				Cursor:   Cursor{Provider: ChatProvider{ID: "openrouter", APIKey: "k", BaseURL: srv.URL, Model: "m", OpenAICompatible: true}},
			}) {
				if f.Kind == FrameContent {
					got.WriteString(f.Text)
				}
			}
			if got.String() != tc.wantContent {
				t.Fatalf("streamed content = %q, want %q", got.String(), tc.wantContent)
			}
		})
	}
}

func TestOpenRouterExtractJSONRetriesWithReasoningEffortNone(t *testing.T) {
	t.Run("recovers_from_empty_content_when_reasoning_exhausts_budget", func(t *testing.T) {
		var bodies []map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			bodies = append(bodies, req)
			w.Header().Set("Content-Type", "application/json")
			if reasoning, ok := req["reasoning"].(map[string]any); ok && reasoning["effort"] == "none" {
				_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"products\":[{\"value\":\"Postmark\"}]}"}}],"usage":{"prompt_tokens":4500,"completion_tokens":210,"completion_tokens_details":{"reasoning_tokens":0}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning":"Thinking through all 10 crawled pages..."}}],"usage":{"prompt_tokens":4500,"completion_tokens":1800,"completion_tokens_details":{"reasoning_tokens":1800}}}`))
		}))
		defer srv.Close()

		c := New(Options{
			Settings: mapSettings{
				"OPENROUTER_API_KEY":   "sk-or-test",
				"OPENROUTER_BASE_URL":  srv.URL,
				"OPENROUTER_MODEL":     "openrouter/free",
				"LLM_DEFAULT_PROVIDER": "openrouter",
			},
			HTTP: srv.Client(),
		})

		obj, err := c.ExtractJSON(context.Background(), "Extract Postmark", "System", 4096)
		if err != nil {
			t.Fatalf("ExtractJSON failed: %v", err)
		}
		if len(bodies) != 2 {
			t.Fatalf("expected 2 requests (initial + reasoning.effort=none retry), got %d", len(bodies))
		}
		if _, hasReasoning := bodies[0]["reasoning"]; hasReasoning {
			t.Fatalf("initial request must not inject reasoning override, got %+v", bodies[0]["reasoning"])
		}
		retryReasoning, _ := bodies[1]["reasoning"].(map[string]any)
		if retryReasoning["effort"] != "none" {
			t.Fatalf("retry request missing reasoning.effort=none: %+v", bodies[1])
		}
		products, _ := obj["products"].([]any)
		if len(products) != 1 {
			t.Fatalf("expected 1 extracted product, got %+v", obj)
		}
	})

	t.Run("recovers_from_partial_json_truncated_by_reasoning_budget", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if reasoning, ok := req["reasoning"].(map[string]any); ok && reasoning["effort"] == "none" {
				_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"{\"company_overview\":[{\"value\":\"Postmark\"}]}"}}],"usage":{"prompt_tokens":4500,"completion_tokens":200}}`))
				return
			}
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"{\"company_overview\":[{\"value\":\"Post","reasoning":"Long thought..."}}],"usage":{"prompt_tokens":4500,"completion_tokens":4096,"completion_tokens_details":{"reasoning_tokens":3960}}}`))
		}))
		defer srv.Close()

		c := New(Options{
			Settings: mapSettings{
				"OPENROUTER_API_KEY":   "sk-or-test",
				"OPENROUTER_BASE_URL":  srv.URL,
				"OPENROUTER_MODEL":     "openrouter/free",
				"LLM_DEFAULT_PROVIDER": "openrouter",
			},
			HTTP: srv.Client(),
		})

		obj, err := c.ExtractJSON(context.Background(), "Extract Postmark", "System", 4096)
		if err != nil {
			t.Fatalf("ExtractJSON failed: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("expected 2 requests, got %d", calls.Load())
		}
		overview, _ := obj["company_overview"].([]any)
		if len(overview) != 1 {
			t.Fatalf("expected parsed company_overview, got %+v", obj)
		}
	})

	t.Run("falls_back_to_empty_response_if_reasoning_override_is_rejected", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if _, ok := req["reasoning"]; ok {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"unsupported parameter: reasoning"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":"","reasoning":"chain of thought"}}]}`))
		}))
		defer srv.Close()

		c := New(Options{
			Settings: mapSettings{
				"OPENROUTER_API_KEY":   "sk-or-test",
				"OPENROUTER_BASE_URL":  srv.URL,
				"OPENROUTER_MODEL":     "openrouter/free",
				"LLM_DEFAULT_PROVIDER": "openrouter",
			},
			HTTP: srv.Client(),
		})

		got, err := c.Complete(context.Background(), CompleteRequest{Prompt: "Hi", MaxTokens: 1800})
		if got != "" || !errors.Is(err, ErrEmptyResponse) {
			t.Fatalf("want empty + ErrEmptyResponse, got %q (err %v)", got, err)
		}
	})
}
