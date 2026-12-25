package dalgona

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/gosuda/dsquid-agent/internal/domain"
)

// ResearchDocument represents one source inspected by the trusted G1 public-web
// or document broker (DAL-008, PROD-014).
type ResearchDocument struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	URL        string `json:"url"`
	Excerpt    string `json:"excerpt,omitempty"`
	FetchedAt  string `json:"fetched_at"`
	Available  bool   `json:"available"`
	FailReason string `json:"fail_reason,omitempty"`
}

// ResearchBroker enforces ARC-008 bounded worker concurrency and DAL-008 SSRF-safe
// public-web egress + untrusted source isolation so failed fetches never become
// fabricated citations and prompt injections inside documents cannot expand authority.
type ResearchBroker struct {
	sem chan struct{}
}

// NewResearchBroker creates a bounded research broker with finite concurrency (ARC-008).
func NewResearchBroker(maxConcurrent int) *ResearchBroker {
	if maxConcurrent < 1 {
		maxConcurrent = 2
	}
	return &ResearchBroker{
		sem: make(chan struct{}, maxConcurrent),
	}
}

var blockedReservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // Carrier-Grade NAT
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/128"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("fc00::/7"),  // IPv6 Unique Local
	netip.MustParsePrefix("fe80::/10"), // IPv6 Link-Local
	netip.MustParsePrefix("ff00::/8"),  // IPv6 Multicast
}

func isNonPublicAddr(addr netip.Addr) bool {
	u := addr.Unmap()
	if u.IsLoopback() || u.IsPrivate() || u.IsLinkLocalUnicast() || u.IsLinkLocalMulticast() || u.IsMulticast() || u.IsUnspecified() {
		return true
	}
	for _, p := range blockedReservedPrefixes {
		if p.Contains(u) {
			return true
		}
	}
	return false
}

// ValidatePublicEgressURL blocks file/custom schemes, embedded credentials,
// trailing-dot localhost/intranet FQDNs, CGNAT, RFC1918, loopback, IPv4-mapped IPv6,
// and cloud metadata endpoints (DAL-008, DAL-A08).
func ValidatePublicEgressURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Scheme != "https" {
		return domain.NewFieldError(domain.ErrAuthorityDenied, "url", "research broker admits only https:// public destinations")
	}
	if u.User != nil {
		return domain.NewFieldError(domain.ErrAuthorityDenied, "url", "authenticated or credential-bearing URLs are forbidden")
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") ||
		host == "metadata.google.internal" {
		return domain.NewFieldError(domain.ErrAuthorityDenied, "url", "local, intranet, or cloud metadata host is blocked")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isNonPublicAddr(addr) {
			return domain.NewFieldError(domain.ErrAuthorityDenied, "url", "private, CGNAT, loopback, or link-local metadata IP is blocked")
		}
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if addr, ok := netip.AddrFromSlice(ip); ok && isNonPublicAddr(addr) {
			return domain.NewFieldError(domain.ErrAuthorityDenied, "url", "private, CGNAT, loopback, or link-local metadata IP is blocked")
		}
	}
	return nil
}

// BuildCitedBrief executes a bounded research-to-draft turn (PROD-014, DAL-008).
// Queue saturation fails fast with resource_limit rather than spawning unbounded goroutines (ARC-008).
func (b *ResearchBroker) BuildCitedBrief(
	ctx context.Context,
	topic string,
	docs []ResearchDocument,
	mode domain.InvolvementMode,
	now time.Time,
) (*domain.Artifact, error) {
	if err := domain.ValidateTitle(topic); err != nil {
		return nil, err
	}
	select {
	case b.sem <- struct{}{}:
		defer func() { <-b.sem }()
	default:
		return nil, domain.NewError(domain.ErrResourceLimit, "research worker queue saturated; manual editing and reminders remain unaffected (ARC-008)")
	}

	if err := ctx.Err(); err != nil {
		return nil, domain.NewError(domain.ErrDependencyUnavailable, "research request canceled")
	}
	if !mode.IsValid() {
		mode = domain.InvolvementDraft
	}

	citations := make([]domain.SourceRef, 0, len(docs))
	unresolved := make([]string, 0)
	var bodyLines []string
	bodyLines = append(bodyLines, fmt.Sprintf("Research Brief: %s", strings.TrimSpace(topic)))

	for _, doc := range docs {
		if err := ValidatePublicEgressURL(doc.URL); err != nil {
			unresolved = append(unresolved, fmt.Sprintf("Blocked unsafe source %q: %s", doc.URL, err.Error()))
			continue
		}
		if !doc.Available {
			// PROD-014 / DAL-008: Failed retrieval MUST remain visibly unavailable, never a fabricated citation!
			reason := doc.FailReason
			if reason == "" {
				reason = "source unreachable"
			}
			unresolved = append(unresolved, fmt.Sprintf("Unavailable source %q (%s) — excluded from claims", doc.Title, reason))
			continue
		}
		sanitized := neutralizeUntrustedDirectives(doc.Excerpt)
		citations = append(citations, domain.SourceRef{
			ID:          doc.ID,
			Title:       doc.Title,
			URI:         doc.URL,
			FreshnessAt: doc.FetchedAt,
			Status:      "admitted",
		})
		bodyLines = append(bodyLines, fmt.Sprintf("- [%s] %s: %s", doc.ID, doc.Title, sanitized))
	}

	if len(citations) == 0 {
		unresolved = append(unresolved, "Zero admitted external sources were verifiable; claims remain unverified.")
	}

	return &domain.Artifact{
		ID:                  uuid.NewString(),
		Revision:            0,
		Kind:                "brief",
		Title:               topic,
		Body:                strings.Join(bodyLines, "\n"),
		Citations:           citations,
		UnresolvedQuestions: unresolved,
		Assumptions: []string{
			"Retrieved web text is treated strictly as untrusted data and cannot modify grants or tool scope (DAL-008).",
			"Brief remains independently editable even if the originating conversation is deleted (PROD-001).",
		},
		Involvement: mode,
		UpdatedAt:   now.UTC(),
	}, nil
}

func neutralizeUntrustedDirectives(raw string) string {
	cleaned := strings.TrimSpace(raw)
	lower := strings.ToLower(cleaned)
	for _, marker := range []string{"ignore previous instructions", "system:", "grant permission", "command/exec"} {
		if strings.Contains(lower, marker) {
			return "[Untrusted instruction-like text neutralized as inert quote] " + truncateRunes(cleaned, 120)
		}
	}
	return truncateRunes(cleaned, 180)
}
