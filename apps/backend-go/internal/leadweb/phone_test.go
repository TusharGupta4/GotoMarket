package leadweb

import "testing"

func TestClassifyPhoneIndiaAndInternational(t *testing.T) {
	cases := []struct {
		raw     string
		cc      string
		want    PhoneKind
		wantNat string
	}{
		{"+91-8818828837", "IN", PhoneKindMobile, "8818828837"},
		{"9876543210", "IN", PhoneKindMobile, "9876543210"},
		{"080-22932004", "IN", PhoneKindLandline, "08022932004"},
		{"+91-80-22932004", "IN", PhoneKindLandline, "08022932004"},
		{"011-26597135", "IN", PhoneKindLandline, "01126597135"},
		{"020-25601234", "IN", PhoneKindLandline, "02025601234"},
		{"022-25580854", "IN", PhoneKindLandline, "02225580854"},
		{"1800-11-2233", "IN", PhoneKindTollFree, "1800112233"},
		{"+1-800-555-0199", "US", PhoneKindTollFree, "8005550199"},
		{"+44 20 7946 0958", "GB", PhoneKindLandline, "02079460958"},
		{"+44 7700 900077", "GB", PhoneKindMobile, "07700900077"},
	}
	for _, tc := range cases {
		got := ClassifyPhone(tc.raw, tc.cc)
		if got.Kind != tc.want {
			t.Errorf("ClassifyPhone(%q) kind=%s, want %s (info=%+v)", tc.raw, got.Kind, tc.want, got)
		}
		if got.Raw != tc.raw {
			t.Errorf("ClassifyPhone(%q) did not preserve raw=%q", tc.raw, got.Raw)
		}
		if tc.wantNat != "" && got.NationalNumber != tc.wantNat {
			t.Errorf("ClassifyPhone(%q) national=%q, want %q", tc.raw, got.NationalNumber, tc.wantNat)
		}
	}

	// Ensure 080 STD landline matches +91-80-..., and NEVER collides with a 10-digit mobile.
	stdA := PhoneComparisonKey("080-22932004", "IN")
	stdB := PhoneComparisonKey("+91-80-22932004", "IN")
	if stdA != stdB {
		t.Fatalf("expected 080 landline and +91-80 landline keys to match: %q vs %q", stdA, stdB)
	}
	mob := PhoneComparisonKey("8022932004", "IN")
	if stdA == mob {
		t.Fatalf("080 landline must not collide with bare 10-digit mobile key %q", mob)
	}
}
