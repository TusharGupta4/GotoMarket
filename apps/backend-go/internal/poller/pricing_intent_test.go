package poller

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/buysignals"
)

func TestPricingPageChangeSkipsGenericHTML(t *testing.T) {
	bodies := []string{
		"<h1>Pricing</h1><p>Pro $49 / month</p>",
		"<h1>Pricing</h1><p>Pro $49 / month</p><footer>copyright 2026 all rights reserved cookie privacy</footer>",
	}
	idx := 0
	d := pcDeps(nil)
	d.Client = &http.Client{Transport: pcRT(func(r *http.Request) (*http.Response, error) {
		body := bodies[idx]
		if idx < len(bodies)-1 {
			idx++
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}

	first := FetchPricing(context.Background(), d, "https://acme.example.com/pricing")
	if !first.OK || first.IntentFingerprint == "" {
		t.Fatalf("first fetch: %+v", first)
	}
	second := FetchPricing(context.Background(), d, "https://acme.example.com/pricing")
	if !second.OK {
		t.Fatalf("second fetch: %+v", second)
	}
	if first.Fingerprint == second.Fingerprint {
		t.Fatal("full fingerprint should change when footer is added")
	}
	if first.IntentFingerprint != second.IntentFingerprint {
		t.Fatal("intent fingerprint must ignore chrome-only edits")
	}
	if buysignals.IsPricingIntentChange(first.VisibleText, second.VisibleText) {
		t.Fatal("generic HTML must not count as pricing intent change")
	}
}

func TestPricingPageChangeDetectsPriceMove(t *testing.T) {
	bodies := []string{
		"<h1>Pricing</h1><p>Pro $49 / month</p>",
		"<h1>Pricing</h1><p>Pro $79 / month</p>",
	}
	idx := 0
	d := pcDeps(nil)
	d.Client = &http.Client{Transport: pcRT(func(r *http.Request) (*http.Response, error) {
		body := bodies[idx]
		if idx < len(bodies)-1 {
			idx++
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
	a := FetchPricing(context.Background(), d, "https://acme.example.com/pricing")
	b := FetchPricing(context.Background(), d, "https://acme.example.com/pricing")
	if a.IntentFingerprint == "" || a.IntentFingerprint == b.IntentFingerprint {
		t.Fatalf("price move must change intent fp: %q -> %q", a.IntentFingerprint, b.IntentFingerprint)
	}
	if !buysignals.IsPricingIntentChange(a.VisibleText, b.VisibleText) {
		t.Fatal("price move should affect buying intent")
	}

	w := pcWatch()
	w.Config = map[string]any{"accounts": []any{
		map[string]any{"account_id": "acc-1", "company": "Acme", "website": "https://acme.example.com/"},
	}}
	w.SignalTypes = []string{"pricing_page_change"}
	w.Cursor = map[string]any{"account_group": map[string]any{
		"acc-1": map[string]any{
			"bootstrapped":         true,
			"pricing_fingerprint":  a.Fingerprint,
			"pricing_intent_fp":    a.IntentFingerprint,
			"pricing_url":          a.URL,
		},
	}}
	idx = 1
	d.Client = &http.Client{Transport: pcRT(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}},
			Body: io.NopCloser(strings.NewReader(bodies[1])), Request: r}, nil
	})}
	ev, _, err := FetchAccountGroup(context.Background(), d, w, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(ev) != 1 || ev[0].SignalType != "pricing_page_change" {
		t.Fatalf("expected pricing intent signal, got %+v", ev)
	}
	if !buysignals.AffectsBuyingIntent(ev[0].SignalType, true) {
		t.Fatal("price move must affect buying intent")
	}
}
