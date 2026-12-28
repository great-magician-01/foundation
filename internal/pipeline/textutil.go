package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

var citationPattern = regexp.MustCompile(`\[S(\d+)\]`)

func NormalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty url")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("invalid url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("unsupported scheme")
	}
	hostName := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	host := hostName
	if port != "" {
		host = net.JoinHostPort(hostName, port)
	} else if strings.Contains(hostName, ":") {
		host = "[" + hostName + "]"
	}
	pathEscaped := u.EscapedPath()
	if pathEscaped == "" {
		pathEscaped = "/"
	}
	if len(pathEscaped) > 1 {
		pathEscaped = strings.TrimRight(pathEscaped, "/")
	}
	q := u.Query()
	for key := range q {
		lk := strings.ToLower(key)
		if strings.HasPrefix(lk, "utm_") || lk == "fbclid" || lk == "gclid" || lk == "mc_cid" || lk == "mc_eid" || lk == "igshid" || lk == "spm" {
			q.Del(key)
		}
	}
	// Keep RawPath alongside Path so encoded delimiters such as %2F stay distinct from "/".
	decodedPath, err := url.PathUnescape(pathEscaped)
	rawPath := pathEscaped
	if err != nil {
		decodedPath = u.Path
		rawPath = ""
	}
	out := &url.URL{Scheme: scheme, Host: host, Path: decodedPath, RawPath: rawPath, RawQuery: q.Encode()}
	return out.String(), nil
}

func URLHash(normalizedURL string) string {
	return HashString(normalizedURL)
}

func HashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func ShortHash(value string, n int) string {
	h := HashString(value)
	if n > 0 && n < len(h) {
		return h[:n]
	}
	return h
}

func HostFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func TruncateRunes(s string, max int) string {
	return textclean.TruncateRunes(s, max)
}

func StripNUL(s string) string {
	return textclean.Clean(s)
}

func lookbackWindowBounds(editionDate string, lookbackHours int, loc *time.Location, now time.Time) (time.Time, time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	date, err := time.ParseInLocation("2006-01-02", editionDate, loc)
	if err != nil {
		return time.Time{}, time.Time{}, false
	}
	endOfDay := date.AddDate(0, 0, 1)
	windowEnd := endOfDay
	if nowInLoc := now.In(loc); nowInLoc.Before(endOfDay) {
		windowEnd = nowInLoc
	}
	if lookbackHours <= 0 {
		lookbackHours = 72
	}
	windowStart := windowEnd.Add(-time.Duration(lookbackHours) * time.Hour)
	return windowStart, windowEnd, true
}

func lookbackWindowStrings(editionDate string, lookbackHours int, loc *time.Location, now time.Time) (string, string) {
	start, end, ok := lookbackWindowBounds(editionDate, lookbackHours, loc, now)
	if !ok {
		return "", ""
	}
	return start.In(locOrLocal(loc)).Format(time.RFC3339), end.In(locOrLocal(loc)).Format(time.RFC3339)
}

func withinLookbackWindow(publishedAt *time.Time, editionDate string, lookbackHours int, loc *time.Location, now time.Time) bool {
	if publishedAt == nil {
		return true
	}
	windowStart, windowEnd, ok := lookbackWindowBounds(editionDate, lookbackHours, loc, now)
	if !ok {
		return true
	}
	p := publishedAt.In(locOrLocal(loc))
	return !p.Before(windowStart) && !p.After(windowEnd)
}

func locOrLocal(loc *time.Location) *time.Location {
	if loc == nil {
		return time.Local
	}
	return loc
}

func SanitizeCitations(markdown string, allowed map[string]bool) string {
	return citationPattern.ReplaceAllStringFunc(markdown, func(token string) string {
		key := strings.Trim(token, "[]")
		if allowed[key] {
			return token
		}
		return ""
	})
}

var (
	markdownLinkPattern     = regexp.MustCompile(`(!?)\[([^\]]*)\]\(\s*([^)\s]+)(?:\s+[^)]*)?\s*\)`)
	markdownAutoLinkPattern = regexp.MustCompile(`<(https?://[^>\s]+)>`)
	bareURLPattern          = regexp.MustCompile(`https?://[^\s<>"\x60\[\](){}*（）【】《》「」『』，。；：！？、]+`)
	horizontalSpacePattern  = regexp.MustCompile(`[ \t]{2,}`)
)

func addAllowedEvidenceURL(allowed map[string]bool, raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	allowed[raw] = true
	if norm, err := NormalizeURL(raw); err == nil {
		allowed[norm] = true
	}
}

func isAllowedEvidenceURL(raw string, allowed map[string]bool) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if allowed[raw] {
		return true
	}
	if norm, err := NormalizeURL(raw); err == nil && allowed[norm] {
		return true
	}
	return false
}

// sanitizeEvidenceLinks strips markdown/bare links that are not backed by cited evidence sources.
func sanitizeEvidenceLinks(markdown string, allowed map[string]bool) string {
	s := StripNUL(markdown)
	s = markdownLinkPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := markdownLinkPattern.FindStringSubmatch(m)
		if len(sub) < 4 {
			return m
		}
		target := strings.Trim(strings.TrimSpace(sub[3]), "<>")
		if isAllowedEvidenceURL(target, allowed) {
			return m
		}
		return sub[2]
	})
	s = markdownAutoLinkPattern.ReplaceAllStringFunc(s, func(m string) string {
		sub := markdownAutoLinkPattern.FindStringSubmatch(m)
		if len(sub) >= 2 && isAllowedEvidenceURL(sub[1], allowed) {
			return m
		}
		return ""
	})
	s = bareURLPattern.ReplaceAllStringFunc(s, func(m string) string {
		core := strings.TrimRightFunc(m, func(r rune) bool {
			return strings.ContainsRune(".,;:!?。，；：！？、", r)
		})
		if core != "" && isAllowedEvidenceURL(core, allowed) {
			return m
		}
		return ""
	})
	return horizontalSpacePattern.ReplaceAllString(s, " ")
}

func sanitizeMarkdownLinks(markdown string, allowed map[string]bool) string {
	return sanitizeEvidenceLinks(markdown, allowed)
}

func HistoryStrings(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var direct []string
	if json.Unmarshal(raw, &direct) == nil {
		return cleanHistory(direct)
	}
	var generic []any
	if json.Unmarshal(raw, &generic) != nil {
		return nil
	}
	out := make([]string, 0, len(generic))
	for _, v := range generic {
		switch x := v.(type) {
		case string:
			out = append(out, x)
		case map[string]any:
			for _, k := range []string{"summary", "title", "result_summary", "text"} {
				if s, ok := x[k].(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
					break
				}
			}
		}
	}
	return cleanHistory(out)
}

func cleanHistory(in []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, TruncateRunes(s, 300))
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func SlugEventKey(raw, title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if unicode.IsSpace(r) {
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}
	if len(slug) > 80 {
		slug = slug[:80]
	}
	if slug == "" {
		slug = "evt-" + ShortHash(strings.ToLower(strings.TrimSpace(title)), 12)
	}
	return slug
}

func DeriveItemKey(kind, eventKey, title string, used map[string]bool) string {
	base := kind + "_" + ShortHash(eventKey+"|"+title, 16)
	key := base
	for i := 2; used[key]; i++ {
		key = fmt.Sprintf("%s_%d", base, i)
	}
	used[key] = true
	return key
}

func SummaryFromMarkdown(markdown string, maxRunes int) string {
	s := strings.TrimSpace(markdown)
	s = strings.ReplaceAll(s, "\r", "")
	lines := strings.Split(s, "\n")
	parts := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#>-* ")
		line = strings.TrimSpace(line)
		if line != "" {
			parts = append(parts, line)
		}
		if len(strings.Join(parts, " ")) > maxRunes*2 {
			break
		}
	}
	s = strings.Join(parts, " ")
	return TruncateRunes(s, maxRunes)
}

func rankCandidates(items []model.Candidate) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.RRFScore != b.RRFScore {
			return a.RRFScore > b.RRFScore
		}
		if a.RRFScore != 0 || b.RRFScore != 0 {
			if a.HitCount != b.HitCount {
				return a.HitCount > b.HitCount
			}
		} else {
			sa, sb := -1.0, -1.0
			if a.Score != nil {
				sa = *a.Score
			}
			if b.Score != nil {
				sb = *b.Score
			}
			if sa != sb {
				return sa > sb
			}
		}
		aa, ab := -1, -1
		if a.Authority != nil {
			aa = *a.Authority
		}
		if b.Authority != nil {
			ab = *b.Authority
		}
		if aa != ab {
			return aa > ab
		}
		if a.PublishedAt != nil && b.PublishedAt != nil && !a.PublishedAt.Equal(*b.PublishedAt) {
			return a.PublishedAt.After(*b.PublishedAt)
		}
		if (a.PublishedAt != nil) != (b.PublishedAt != nil) {
			return a.PublishedAt != nil
		}
		return a.ID < b.ID
	})
}

func NormalizeDomainInput(raw string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(raw))
	if d == "" {
		return "", false
	}
	if strings.Contains(d, "://") {
		if u, err := url.Parse(d); err == nil && u.Hostname() != "" {
			d = u.Hostname()
		}
	}
	d = strings.TrimPrefix(d, "*.")
	if idx := strings.IndexAny(d, "/?#"); idx >= 0 {
		d = d[:idx]
	}
	if idx := strings.IndexByte(d, ':'); idx >= 0 {
		d = d[:idx]
	}
	d = strings.TrimSuffix(strings.TrimSpace(d), ".")
	if len(d) < 3 || len(d) > 253 || !strings.Contains(d, ".") {
		return "", false
	}
	for _, r := range d {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return "", false
	}
	if strings.HasPrefix(d, ".") || strings.Contains(d, "..") {
		return "", false
	}
	return d, true
}

func CleanDomainInputs(in []string, maxItems int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		d, ok := NormalizeDomainInput(raw)
		if !ok || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
		if maxItems > 0 && len(out) >= maxItems {
			break
		}
	}
	return out
}

func DomainMatches(host, domain string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	h = strings.TrimPrefix(h, "www.")
	d = strings.TrimPrefix(d, "www.")
	if h == "" || d == "" {
		return false
	}
	return h == d || strings.HasSuffix(h, "."+d)
}

func hostMatchesAnyDomain(host string, domains []string) bool {
	if len(domains) == 0 {
		return false
	}
	for _, d := range domains {
		if DomainMatches(host, d) {
			return true
		}
	}
	return false
}

func isExcludedDomainURL(rawURL string, excludeDomains []string) bool {
	if len(excludeDomains) == 0 {
		return false
	}
	return hostMatchesAnyDomain(HostFromURL(rawURL), excludeDomains)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
