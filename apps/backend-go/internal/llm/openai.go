package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxResponseBytes = 16 << 20

// orderedObject marshals its fields in insertion order (Python dict order), so
// request bodies keep the key order the providers have always received.
type orderedObject []kv

type kv struct {
	K string
	V any
}

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.K)
		v, err := json.Marshal(f.V)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// httpStatusError is a non-200 provider answer: "HTTP 429: message".
type httpStatusError struct {
	Status int
	Msg    string
}

func (e *httpStatusError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Msg) }

// timeoutError reports an exceeded LLM_HTTP_TIMEOUT.
type timeoutError struct{ d time.Duration }

func (e *timeoutError) Error() string { return fmt.Sprintf("request timed out after %s", e.d) }

func (c *Client) callOpenAI(ctx context.Context, p Provider, req CompleteRequest, temp float64) (string, error) {
	out, retryDisable, err := c.callOpenAIOnce(ctx, p, req, temp)
	// Reasoning-server reliability: a thinking model that spent the whole
	// token budget on its reasoning block answers with empty content (or
	// truncates content at finish_reason="length" after spending tokens on
	// reasoning). Retry once with provider-appropriate thinking suppression
	// unless the caller/operator already suppressed it.
	if err == nil && retryDisable && canDisableThinking(p.ID, p.ExtraBody) {
		c.o.Log.Debug("llm: provider returned empty or reasoning-truncated content; retrying with thinking disabled", "provider", p.ID)
		p2 := p
		p2.ExtraBody = withDisableThinking(p.ID, p.ExtraBody)
		out2, _, err2 := c.callOpenAIOnce(ctx, p2, req, temp)
		if err2 != nil || out2 == "" {
			return out, err
		}
		return out2, nil
	}
	return out, err
}

type disableThinkingRule struct {
	section string
	key     string
	val     any
}

var disableThinkingRules = map[string]disableThinkingRule{
	CustomOpenAIID: {section: "chat_template_kwargs", key: "enable_thinking", val: false},
	OpenRouterID:   {section: "reasoning", key: "effort", val: "none"},
}

func canDisableThinking(providerID string, extra map[string]any) bool {
	rule, ok := disableThinkingRules[providerID]
	if !ok {
		return false
	}
	sec, ok := extra[rule.section].(map[string]any)
	if !ok {
		return true
	}
	if providerID == OpenRouterID {
		if enabled, ok := sec["enabled"].(bool); ok && !enabled {
			return false
		}
	}
	return sec[rule.key] != rule.val
}

func withDisableThinking(providerID string, extra map[string]any) map[string]any {
	rule, ok := disableThinkingRules[providerID]
	if !ok {
		return extra
	}
	out := make(map[string]any, len(extra)+1)
	for k, v := range extra {
		out[k] = v
	}
	secOut := map[string]any{}
	if existing, ok := extra[rule.section].(map[string]any); ok {
		for k, v := range existing {
			secOut[k] = v
		}
	}
	secOut[rule.key] = rule.val
	out[rule.section] = secOut
	return out
}

func hasNonEmptyReasoning(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	default:
		return false
	}
}

func hasReasoningOutput(msgContent, reasoning, reasoningContent any, reasoningTokens float64) bool {
	if reasoningTokens > 0 || hasNonEmptyReasoning(reasoning) || hasNonEmptyReasoning(reasoningContent) {
		return true
	}
	if s, ok := msgContent.(string); ok {
		return SanitizeReasoning(s) != s
	}
	return false
}

func (c *Client) callOpenAIOnce(ctx context.Context, p Provider, req CompleteRequest, temp float64) (string, bool, error) {
	msgs := make([]orderedObject, 0, 2)
	if req.System != "" {
		msgs = append(msgs, orderedObject{{"role", "system"}, {"content", req.System}})
	}
	msgs = append(msgs, orderedObject{{"role", "user"}, {"content", req.Prompt}})
	fields := orderedObject{
		{"model", p.Model}, {"messages", msgs}, {p.TokenParam, req.MaxTokens}, {"temperature", temp},
	}
	for k, v := range p.ExtraBody {
		fields = append(fields, kv{k, v})
	}
	body, err := json.Marshal(fields)
	if err != nil {
		return "", false, err
	}

	timeout := c.o.Config.HTTPTimeout
	if p.Timeout > 0 {
		timeout = p.Timeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	hreq, err := http.NewRequestWithContext(cctx, http.MethodPost, p.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", false, stripURL(err)
	}
	if p.APIKey != "" {
		// custom_openai may run against a server without authentication.
		hreq.Header.Set("Authorization", "Bearer "+p.APIKey)
	}
	hreq.Header.Set("Content-Type", "application/json")
	resp, err := c.o.HTTP.Do(hreq)
	if err != nil {
		return "", false, c.wrapTransportErr(ctx, cctx, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", false, c.wrapTransportErr(ctx, cctx, err)
	}

	var data struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          any `json:"content"`
				Reasoning        any `json:"reasoning"`
				ReasoningContent any `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens            float64 `json:"prompt_tokens"`
			CompletionTokens        float64 `json:"completion_tokens"`
			CompletionTokensDetails struct {
				ReasoningTokens float64 `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	jsonErr := json.Unmarshal(raw, &data)

	if resp.StatusCode != http.StatusOK {
		// Python parsed the body first, so a non-JSON error page surfaced as an
		// unrelated decode error; the status line is reported here.
		msg := ""
		if jsonErr != nil {
			msg = strings.TrimSpace(string(raw))
		} else if len(data.Error) > 0 {
			var obj map[string]any
			var s string
			switch {
			case json.Unmarshal(data.Error, &obj) == nil && obj != nil:
				if m, ok := obj["message"].(string); ok {
					msg = m
				}
			case json.Unmarshal(data.Error, &s) == nil:
				msg = s
			default:
				msg = string(data.Error)
			}
		}
		return "", false, &httpStatusError{Status: resp.StatusCode, Msg: truncRunes(msg, 100)}
	}
	if jsonErr != nil {
		return "", false, fmt.Errorf("invalid JSON in provider response: %w", jsonErr)
	}

	prompt, completion := int(data.Usage.PromptTokens), int(data.Usage.CompletionTokens)
	c.usage.add(prompt, completion, p.ID, 0, 0)
	c.record(ctx, UsageRecord{
		Provider: p.ID, Model: p.Model, PromptTokens: prompt, CompletionTokens: completion,
		RateLimit:     headerInt(resp.Header, "X-RateLimit-Limit", "x-ratelimit-limit-requests"),
		RateRemaining: headerInt(resp.Header, "X-RateLimit-Remaining", "x-ratelimit-remaining-requests"),
		RateReset:     headerStr(resp.Header, "X-RateLimit-Reset", "x-ratelimit-reset-requests"),
	})

	if len(data.Choices) == 0 {
		return "", true, nil
	}
	ch := data.Choices[0]
	if text := extractMessageContent(ch.Message.Content); text != "" {
		reasoningTruncated := ch.FinishReason == "length" && hasReasoningOutput(
			ch.Message.Content,
			ch.Message.Reasoning,
			ch.Message.ReasoningContent,
			data.Usage.CompletionTokensDetails.ReasoningTokens,
		)
		return text, reasoningTruncated, nil
	}
	// Never fall back to message.reasoning / reasoning_content: internal
	// chain-of-thought must never be returned as user-facing content or
	// persisted into workbook enrichment values.
	return "", true, nil
}

// extractMessageContent extracts user-facing text from an OpenAI-compatible
// message.content field (string or list of text parts) and strips inline
// reasoning blocks. Returns "" if no usable content remains.
func extractMessageContent(content any) string {
	var raw string
	switch v := content.(type) {
	case string:
		raw = v
	case []any:
		var b strings.Builder
		for _, item := range v {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := part["type"].(string)
			if typ != "" && typ != "text" {
				continue
			}
			if txt, ok := part["text"].(string); ok {
				b.WriteString(txt)
			}
		}
		raw = b.String()
	default:
		return ""
	}
	return strings.TrimSpace(SanitizeReasoning(raw))
}

// asciiLowerBytes returns a byte-for-byte ASCII-lowercased copy of s. Because
// non-ASCII bytes (>= 0x80) are untouched, len(out) == len(s) always holds,
// preventing Unicode byte-offset desynchronization (e.g. U+0130 'İ').
func asciiLowerBytes(s string) []byte {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b[i] = c
	}
	return b
}

func isASCIIWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// matchReasoningTag inspects low[i:] (starting at '<') for a reasoning tag:
// <think>, </think>, <thinking>, </thinking>, <thought>, </thought> with
// optional ASCII whitespace inside the angle brackets (e.g. "<think >",
// "</think >", "< think\n>"). Returns (isClose, nextIndex, matched).
func matchReasoningTag(low []byte, i int) (isClose bool, next int, ok bool) {
	n := len(low)
	if i >= n || low[i] != '<' {
		return false, 0, false
	}
	j := i + 1
	for j < n && isASCIIWS(low[j]) {
		j++
	}
	if j < n && low[j] == '/' {
		isClose = true
		j++
		for j < n && isASCIIWS(low[j]) {
			j++
		}
	}
	nameStart := j
	for j < n && low[j] >= 'a' && low[j] <= 'z' {
		j++
	}
	name := string(low[nameStart:j])
	if name != "think" && name != "thinking" && name != "thought" {
		return false, 0, false
	}
	for j < n && isASCIIWS(low[j]) {
		j++
	}
	if j >= n || low[j] != '>' {
		return false, 0, false
	}
	return isClose, j + 1, true
}

// SanitizeReasoning removes inline reasoning blocks (<think>...</think>,
// <thinking>...</thinking>, <thought>...</thought>, including nested blocks,
// multiple blocks, whitespace variants such as "<think >" / "</think >", and
// unclosed trailing blocks). If an orphan closing tag (e.g. "</think>" without
// an opening tag, produced when a chat template prefills "<think>") appears,
// all preceding content is treated as leaked reasoning and discarded.
func SanitizeReasoning(s string) string {
	if s == "" || strings.IndexByte(s, '<') < 0 {
		return s
	}
	low := asciiLowerBytes(s)
	var out strings.Builder
	depth := 0
	for i := 0; i < len(s); {
		if low[i] == '<' {
			if isClose, next, ok := matchReasoningTag(low, i); ok {
				if isClose {
					if depth > 0 {
						depth--
					} else {
						// Orphan closing tag: everything emitted before this tag
						// was internal reasoning prefilled without an opening tag.
						out.Reset()
					}
				} else {
					depth++
				}
				i = next
				continue
			}
		}
		if depth == 0 {
			out.WriteByte(s[i])
		}
		i++
	}
	return out.String()
}

// wrapTransportErr maps a failed request to a short error: an exceeded
// LLM_HTTP_TIMEOUT becomes a timeoutError, anything else keeps its text.
func (c *Client) wrapTransportErr(parent, req context.Context, err error) error {
	if parent.Err() == nil && errors.Is(req.Err(), context.DeadlineExceeded) {
		return &timeoutError{reqTimeoutOf(req)}
	}
	return stripURL(err)
}

// reqTimeoutOf is the request context's remaining deadline, so a timeoutError
// reports the per-provider timeout (CUSTOM_OPENAI_HTTP_TIMEOUT) when one is set.
func reqTimeoutOf(req context.Context) time.Duration {
	if d, ok := req.Deadline(); ok {
		return time.Until(d).Round(time.Millisecond)
	}
	return 0
}

// urlFreeError is a transport error whose request URL has been reduced to its host: the path, query and
// userinfo of an operator-set base URL must not end up in usage errors or logs.
type urlFreeError struct {
	op, host string
	err      error
}

func (e *urlFreeError) Error() string { return e.op + " " + e.host + ": " + e.err.Error() }
func (e *urlFreeError) Unwrap() error { return e.err }

// stripURL replaces the *url.Error of a failed request with host-only text (errors.Is/As still reach the cause).
func stripURL(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	host := "invalid-url"
	if u, perr := url.Parse(ue.URL); perr == nil && u.Host != "" {
		host = u.Host
	}
	return &urlFreeError{op: ue.Op, host: host, err: ue.Err}
}

func headerStr(h http.Header, names ...string) string {
	for _, n := range names {
		if v := h.Get(n); v != "" {
			return v
		}
	}
	return ""
}

// headerInt is the first non-empty header as an int, 0 when absent or not a
// number (Python's int() raised on garbage and discarded the usage row).
func headerInt(h http.Header, names ...string) int {
	n, err := strconv.Atoi(strings.TrimSpace(headerStr(h, names...)))
	if err != nil {
		return 0
	}
	return n
}
