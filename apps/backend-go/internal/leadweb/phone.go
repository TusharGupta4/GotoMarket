package leadweb

import "strings"

// PhoneKind classifies a phone number without guessing.
type PhoneKind string

const (
	PhoneKindMobile   PhoneKind = "mobile"
	PhoneKindLandline PhoneKind = "landline"
	PhoneKindTollFree PhoneKind = "toll_free"
	PhoneKindUnknown  PhoneKind = "unknown"
)

// PhoneInfo holds preserved raw, normalized, and classified phone metadata.
type PhoneInfo struct {
	Raw            string    `json:"raw"`
	Normalized     string    `json:"normalized"`
	NationalNumber string    `json:"national_number,omitempty"`
	CountryCode    string    `json:"country_code,omitempty"`
	Kind           PhoneKind `json:"kind"`
}

// ClassifyPhone parses raw into a country-aware PhoneInfo while preserving the
// original string and preventing leading-zero STD stripping bugs.
func ClassifyPhone(raw, defaultCountry string) PhoneInfo {
	rawTrim := strings.TrimSpace(raw)
	if rawTrim == "" {
		return PhoneInfo{Kind: PhoneKindUnknown}
	}
	hasPlus := strings.HasPrefix(rawTrim, "+")
	var b strings.Builder
	for _, r := range rawTrim {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	if len(digits) < 7 {
		return PhoneInfo{Raw: rawTrim, Normalized: digits, Kind: PhoneKindUnknown}
	}

	defCC := strings.ToUpper(strings.TrimSpace(defaultCountry))
	if defCC == "" || defCC == "INDIA" {
		defCC = "IN"
	}

	// Explicit international prefixes
	if hasPlus {
		switch {
		case strings.HasPrefix(digits, "91") && len(digits) >= 12:
			return classifyIndiaDigits(rawTrim, digits[2:], true)
		case strings.HasPrefix(digits, "1") && len(digits) == 11:
			return classifyNANPDigits(rawTrim, digits[1:])
		case strings.HasPrefix(digits, "44") && len(digits) >= 11:
			return classifyUKDigits(rawTrim, digits[2:])
		default:
			return PhoneInfo{
				Raw:            rawTrim,
				Normalized:     "+" + digits,
				NationalNumber: digits,
				Kind:           PhoneKindUnknown,
			}
		}
	}

	// Unprefixed numbers with India default
	if defCC == "IN" {
		if strings.HasPrefix(digits, "91") && len(digits) == 12 {
			return classifyIndiaDigits(rawTrim, digits[2:], true)
		}
		if strings.HasPrefix(digits, "1800") || strings.HasPrefix(digits, "1860") {
			return PhoneInfo{
				Raw:            rawTrim,
				Normalized:     digits,
				NationalNumber: digits,
				CountryCode:    "IN",
				Kind:           PhoneKindTollFree,
			}
		}
		if strings.HasPrefix(digits, "0") {
			return classifyIndiaDigits(rawTrim, digits, false)
		}
		if len(digits) == 10 && digits[0] >= '6' && digits[0] <= '9' {
			return PhoneInfo{
				Raw:            rawTrim,
				Normalized:     "+91" + digits,
				NationalNumber: digits,
				CountryCode:    "IN",
				Kind:           PhoneKindMobile,
			}
		}
		// 7-8 digit bare local landline without STD code
		if len(digits) >= 7 && len(digits) <= 8 {
			return PhoneInfo{
				Raw:            rawTrim,
				Normalized:     digits,
				NationalNumber: digits,
				CountryCode:    "IN",
				Kind:           PhoneKindLandline,
			}
		}
	}

	return PhoneInfo{
		Raw:            rawTrim,
		Normalized:     digits,
		NationalNumber: digits,
		CountryCode:    defCC,
		Kind:           PhoneKindUnknown,
	}
}

func classifyIndiaDigits(raw, sub string, hadCountryPrefix bool) PhoneInfo {
	if strings.HasPrefix(sub, "1800") || strings.HasPrefix(sub, "1860") {
		return PhoneInfo{
			Raw:            raw,
			Normalized:     sub,
			NationalNumber: sub,
			CountryCode:    "IN",
			Kind:           PhoneKindTollFree,
		}
	}
	// STD landline: leading 0 + 10 digits (e.g. 08012345678, 01126597135, 02025601234, 02225580854)
	// or leading 0 + 9 digits (some 4-digit STD + 6-digit numbers).
	if strings.HasPrefix(sub, "0") && len(sub) >= 10 && len(sub) <= 12 {
		noZero := strings.TrimLeft(sub, "0")
		if len(noZero) >= 8 {
			return PhoneInfo{
				Raw:            raw,
				Normalized:     "+91" + noZero,
				NationalNumber: sub, // preserve leading 0
				CountryCode:    "IN",
				Kind:           PhoneKindLandline,
			}
		}
	}
	// +91 followed by STD code (e.g. +91-80-12345678, +91-11-26597135, +91-22-25580854, +91-20-25601234)
	if hadCountryPrefix && len(sub) == 10 {
		if isIndiaSTDCodedTenDigit(sub) {
			return PhoneInfo{
				Raw:            raw,
				Normalized:     "+91" + sub,
				NationalNumber: "0" + sub,
				CountryCode:    "IN",
				Kind:           PhoneKindLandline,
			}
		}
		if sub[0] >= '6' && sub[0] <= '9' {
			return PhoneInfo{
				Raw:            raw,
				Normalized:     "+91" + sub,
				NationalNumber: sub,
				CountryCode:    "IN",
				Kind:           PhoneKindMobile,
			}
		}
		return PhoneInfo{
			Raw:            raw,
			Normalized:     "+91" + sub,
			NationalNumber: "0" + sub,
			CountryCode:    "IN",
			Kind:           PhoneKindLandline,
		}
	}
	return PhoneInfo{
		Raw:            raw,
		Normalized:     digitsWithPrefix("+91", sub),
		NationalNumber: sub,
		CountryCode:    "IN",
		Kind:           PhoneKindUnknown,
	}
}

// isIndiaSTDCodedTenDigit detects major Indian 2/3-digit STD prefixes when dialed
// with +91 (where 80/821/712 etc. could otherwise look like 6-9 mobile prefixes).
func isIndiaSTDCodedTenDigit(sub string) bool {
	if len(sub) != 10 {
		return false
	}
	if sub[0] >= '1' && sub[0] <= '5' {
		return true
	}
	for _, p2 := range []string{"80", "79", "61"} {
		if strings.HasPrefix(sub, p2) {
			return true
		}
	}
	return false
}

func classifyNANPDigits(raw, sub string) PhoneInfo {
	kind := PhoneKindUnknown
	if len(sub) == 10 {
		switch sub[:3] {
		case "800", "888", "877", "866", "855", "844", "833":
			kind = PhoneKindTollFree
		}
	}
	return PhoneInfo{
		Raw:            raw,
		Normalized:     "+1" + sub,
		NationalNumber: sub,
		CountryCode:    "US",
		Kind:           kind,
	}
}

func classifyUKDigits(raw, sub string) PhoneInfo {
	sub = strings.TrimPrefix(sub, "0")
	kind := PhoneKindUnknown
	switch {
	case strings.HasPrefix(sub, "800") || strings.HasPrefix(sub, "808"):
		kind = PhoneKindTollFree
	case strings.HasPrefix(sub, "7"):
		kind = PhoneKindMobile
	case strings.HasPrefix(sub, "1") || strings.HasPrefix(sub, "2"):
		kind = PhoneKindLandline
	}
	return PhoneInfo{
		Raw:            raw,
		Normalized:     "+44" + sub,
		NationalNumber: "0" + sub,
		CountryCode:    "GB",
		Kind:           kind,
	}
}

func digitsWithPrefix(prefix, sub string) string {
	if strings.HasPrefix(sub, "0") {
		return prefix + strings.TrimLeft(sub, "0")
	}
	return prefix + sub
}

// PhoneComparisonKey returns a collision-safe canonical comparison key that prevents
// 11-digit STD landlines (08012345678) from colliding with 10-digit mobiles (8012345678).
func PhoneComparisonKey(raw, defaultCountry string) string {
	info := ClassifyPhone(raw, defaultCountry)
	if info.Normalized == "" {
		return ""
	}
	return info.CountryCode + ":" + string(info.Kind) + ":" + info.Normalized
}
