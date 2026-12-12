package collect

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const cnameLookupTimeout = 2 * time.Second

// Known SaaS CNAME targets → vendor (ERP vs LMS).
var cnameVendorDomains = []struct {
	Domain string
	Name   string
	Kind   string
}{
	// ERP
	{"icloudems.com", "iCloudEMS", vendorKindERP},
	{"cloudems.com", "iCloudEMS", vendorKindERP},
	{"tcsion.com", "TCS iON", vendorKindERP},
	{"collpoll.com", "CollPoll", vendorKindERP},
	{"camu.in", "Camu", vendorKindERP},
	{"mycamu.com", "Camu", vendorKindERP},
	{"mastersoft.co.in", "MasterSoft", vendorKindERP},
	{"mastersofterp.in", "MasterSoft", vendorKindERP},
	{"serosoft.in", "Serosoft", vendorKindERP},
	{"academiaerp.com", "Academia", vendorKindERP},
	{"fedena.com", "Fedena", vendorKindERP},
	{"edumerge.com", "Edumerge", vendorKindERP},
	{"junocampus.com", "Juno Campus", vendorKindERP},
	{"linways.com", "Linways", vendorKindERP},
	{"entab.in", "Entab", vendorKindERP},
	{"samarth.edu.in", "Samarth", vendorKindERP},
	{"samarth.ac.in", "Samarth", vendorKindERP},
	// LMS
	{"moodlecloud.com", "Moodle", vendorKindLMS},
	{"instructure.com", "Canvas", vendorKindLMS},
	{"canvaslms.com", "Canvas", vendorKindLMS},
	{"blackboard.com", "Blackboard", vendorKindLMS},
	{"classroom.google.com", "Google Classroom", vendorKindLMS},
}

// isPublicPortalHost rejects empty, localhost, and private/link-local hosts.
func isPublicPortalHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	host = strings.TrimSuffix(host, ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast()
	}
	// Heuristic: skip obvious internal names.
	if strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return false
	}
	return strings.Contains(host, ".")
}

// LookupPortalCNAME resolves CNAME for host with a short timeout.
// Exported for tests via MatchCNAMEVendor; lookup is swappable in tests.
var lookupCNAME = func(ctx context.Context, host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", nil
	}
	if _, has := ctx.Deadline(); !has {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, cnameLookupTimeout)
		defer cancel()
	}
	type result struct {
		cname string
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := net.LookupCNAME(host)
		ch <- result{c, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-ch:
		return r.cname, r.err
	}
}

// MatchCNAMEVendor maps a CNAME target to an ERP/LMS vendor name.
func MatchCNAMEVendor(cname string) (name, kind string) {
	low := strings.ToLower(strings.TrimSpace(cname))
	low = strings.TrimSuffix(low, ".")
	if low == "" {
		return "", ""
	}
	for _, v := range cnameVendorDomains {
		d := strings.ToLower(v.Domain)
		if low == d || strings.HasSuffix(low, "."+d) {
			return v.Name, v.Kind
		}
	}
	return "", ""
}

func hostFromPortalURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

// FingerprintPortalCNAMEs looks up CNAME records for portal hosts and stamps vendors.
func FingerprintPortalCNAMEs(ctx context.Context, det *ERPDetection) {
	if det == nil || len(det.PortalURLs) == 0 {
		return
	}
	seenHost := map[string]bool{}
	for i, pu := range det.PortalURLs {
		if i >= 5 || ctx.Err() != nil {
			break
		}
		host := hostFromPortalURL(pu)
		if host == "" || seenHost[host] || !isPublicPortalHost(host) {
			continue
		}
		seenHost[host] = true
		cctx, cancel := context.WithTimeout(ctx, cnameLookupTimeout)
		cname, err := lookupCNAME(cctx, host)
		cancel()
		if err != nil || strings.TrimSpace(cname) == "" {
			continue
		}
		name, kind := MatchCNAMEVendor(cname)
		if name == "" {
			continue
		}
		applyVendorHit(det, nil, name, kind, DetectionMethodCNAME, pu)
	}
}

const (
	DetectionMethodCNAME        = "cname"
	DetectionMethodPortalHTML   = "portal_html"
	DetectionMethodHomepageHTML = "homepage_html"
)

func applyVendorHit(det *ERPDetection, avail ModuleAvailability, name, kind, method, evidenceURL string) {
	if det == nil || name == "" {
		return
	}
	det.FacilitiesDetected = appendUniqueStr(det.FacilitiesDetected, name)
	if evidenceURL != "" {
		det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, evidenceURL)
	}
	switch kind {
	case vendorKindERP:
		if det.ERPVendor == "" {
			det.ERPVendor = name
			det.Vendor = name
			if det.DetectionMethod == "" || det.DetectionMethod == DetectionMethodHomepageHTML {
				det.DetectionMethod = method
			}
			if method == DetectionMethodCNAME {
				det.DetectionMethod = DetectionMethodCNAME
			}
		}
		if avail != nil {
			markModuleAvailable(avail, "ERP", evidenceURL)
		}
	case vendorKindLMS:
		if det.LMSVendor == "" {
			det.LMSVendor = name
			if det.DetectionMethod == "" {
				det.DetectionMethod = method
			}
		}
		// Never promote LMS into Vendor/ERPVendor.
	}
}

// FingerprintPortalLoginHTML inspects title/meta/script/link/footer for vendor signatures.
func FingerprintPortalLoginHTML(html, pageURL string, det *ERPDetection, avail ModuleAvailability) {
	if det == nil || strings.TrimSpace(html) == "" {
		return
	}
	low := strings.ToLower(html)
	// Focus on high-signal tags + footer-ish tail.
	blob := extractPortalFingerprintBlob(html)
	lowBlob := strings.ToLower(blob)
	if lowBlob == "" {
		lowBlob = low
	}
	beforeERP, beforeLMS := det.ERPVendor, det.LMSVendor
	applyVendorNeedles(lowBlob, pageURL, det, avail)
	// Extra script/link host matching for CNAME-equivalent CDN hosts.
	for _, v := range cnameVendorDomains {
		if strings.Contains(lowBlob, strings.ToLower(v.Domain)) {
			applyVendorHit(det, avail, v.Name, v.Kind, DetectionMethodPortalHTML, pageURL)
		}
	}
	if (det.ERPVendor != "" && det.ERPVendor != beforeERP) || (det.LMSVendor != "" && det.LMSVendor != beforeLMS) {
		det.DetectionMethod = DetectionMethodPortalHTML
		det.EvidenceURLs = appendUniqueStr(det.EvidenceURLs, pageURL)
	}
}

func extractPortalFingerprintBlob(html string) string {
	var parts []string
	// title
	if m := regexpTitle.FindStringSubmatch(html); len(m) > 1 {
		parts = append(parts, m[1])
	}
	// meta content
	for _, m := range regexpMeta.FindAllStringSubmatch(html, 20) {
		if len(m) > 1 {
			parts = append(parts, m[1])
		}
	}
	// script src + link href
	for _, m := range regexpScriptSrc.FindAllStringSubmatch(html, 40) {
		if len(m) > 1 {
			parts = append(parts, m[1])
		}
	}
	for _, m := range regexpLinkHref.FindAllStringSubmatch(html, 40) {
		if len(m) > 1 {
			parts = append(parts, m[1])
		}
	}
	// footer / copyright region (last 2.5k chars)
	if len(html) > 2500 {
		parts = append(parts, html[len(html)-2500:])
	} else {
		parts = append(parts, html)
	}
	return strings.Join(parts, "\n")
}

var (
	regexpTitle     = mustRE(`(?is)<title[^>]*>(.*?)</title>`)
	regexpMeta      = mustRE(`(?i)<meta[^>]+content=["']([^"']+)["']`)
	regexpScriptSrc = mustRE(`(?i)<script[^>]+src=["']([^"']+)["']`)
	regexpLinkHref  = mustRE(`(?i)<link[^>]+href=["']([^"']+)["']`)
)

func mustRE(expr string) *regexp.Regexp {
	return regexp.MustCompile(expr)
}
