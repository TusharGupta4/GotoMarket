package buysignals

import (
	"testing"
	"time"
)

func TestDecayHalfLife(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	half := now.Add(-14 * 24 * time.Hour)
	got := Decay(now, half)
	if got < 0.45 || got > 0.55 {
		t.Fatalf("half-life decay = %v, want ~0.5", got)
	}
	if Decay(now, now) != 1 {
		t.Fatal("fresh signal should be 1")
	}
}

func TestEffectiveWeight(t *testing.T) {
	now := time.Now().UTC()
	w := EffectiveWeight(10, 0.5, now, now)
	if w != 5 {
		t.Fatalf("got %v want 5", w)
	}
}

func TestIsPricingIntentChange(t *testing.T) {
	if IsPricingIntentChange("Pro $49 / month", "Pro $79 / month") != true {
		t.Fatal("price change should affect intent")
	}
	if IsPricingIntentChange("Welcome to Acme", "Welcome to Acme — updated footer copyright 2026") {
		t.Fatal("generic footer edit must not affect buying intent")
	}
	if IsPricingIntentChange("hello", "hello cookie policy privacy") {
		t.Fatal("nav/privacy chrome must not affect intent")
	}
	if !IsPricingIntentChange("Starter plan", "Starter plan $29 per seat") {
		t.Fatal("new price token should affect intent")
	}
}

func TestAffectsBuyingIntent(t *testing.T) {
	if AffectsBuyingIntent(TypeWebsiteChange, true) {
		t.Fatal("website_change never affects intent")
	}
	if AffectsBuyingIntent(TypePricingChange, false) {
		t.Fatal("non-intent pricing must not affect")
	}
	if !AffectsBuyingIntent(TypePricingChange, true) {
		t.Fatal("intent pricing should affect")
	}
	if !AffectsBuyingIntent(TypeHiring, true) {
		t.Fatal("hiring should affect")
	}
}

func TestIntentFingerprintIgnoresChrome(t *testing.T) {
	a := IntentFingerprint("Pro plan $49 per month")
	b := IntentFingerprint("Pro plan $49 per month cookie privacy footer copyright all rights reserved")
	if a == "" || a != b {
		t.Fatalf("chrome edits must not change intent fingerprint: %q vs %q", a, b)
	}
	c := IntentFingerprint("Pro plan $79 per month")
	if a == c {
		t.Fatal("price change must change intent fingerprint")
	}
}

func TestAttachParseMeta(t *testing.T) {
	m := BuildMeta(TypeHiring, "JobSpy", "https://x", 8, time.Now().UTC(), true)
	desc := AttachMeta("Active hiring", m)
	got, ok := ParseMeta(desc)
	if !ok || !got.IntentAffect || got.Confidence <= 0 {
		t.Fatalf("parse meta failed: ok=%v got=%+v", ok, got)
	}
}
