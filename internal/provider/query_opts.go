package provider

import (
	"strings"
	"time"
)

func clampInt(v, min, max, def int) int {
	if v <= 0 {
		return def
	}
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func validDateParam(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func normalizeTavilyLanguage(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "zh" {
		return "zh-cn"
	}
	parts := strings.Split(s, "-")
	if len(parts) == 1 {
		if len(parts[0]) != 2 || !isASCIILower(parts[0]) {
			return ""
		}
		return parts[0]
	}
	if len(parts) == 2 && len(parts[0]) == 2 && isASCIILower(parts[0]) && len(parts[1]) == 2 && isASCIILower(parts[1]) {
		return parts[0] + "-" + parts[1]
	}
	return ""
}

func isASCIILower(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return len(s) > 0
}

func cleanDomainList(in []string, maxItems int) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, d := range in {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		d = strings.TrimPrefix(d, "https://")
		d = strings.TrimPrefix(d, "http://")
		d = strings.TrimPrefix(d, "*.")
		if idx := strings.IndexAny(d, "/?#"); idx >= 0 {
			d = d[:idx]
		}
		d = strings.TrimSpace(d)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
		if len(out) >= maxItems {
			break
		}
	}
	return out
}

func buildDeepSeekWireQuery(req SearchRequest) string {
	q := strings.TrimSpace(req.Query)
	lower := strings.ToLower(q)
	if validDateParam(req.StartDate) && !strings.Contains(lower, "after:") {
		q += " after:" + req.StartDate
	}
	if validDateParam(req.EndDate) && !strings.Contains(lower, "before:") {
		q += " before:" + req.EndDate
	}
	if req.DomainMode == "restrict" {
		if domains := cleanDomainList(req.IncludeDomains, 20); len(domains) > 0 && !strings.Contains(strings.ToLower(q), "site:") {
			parts := make([]string, 0, len(domains))
			for _, d := range domains {
				parts = append(parts, "site:"+d)
			}
			q += " " + strings.Join(parts, " OR ")
		}
	}
	return q
}
