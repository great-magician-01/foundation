package pipeline

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/great-magician-01/foundation/internal/model"
)

var (
	asciiWordPattern   = regexp.MustCompile(`[a-z0-9]+`)
	versionNumPattern  = regexp.MustCompile(`\d+\.\d+`)
	quotedTitlePattern = regexp.MustCompile(`[《「『]([^》」』]{2,40})[》」』]`)
)

var genericSearchWords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "from": true, "that": true, "this": true,
	"new": true, "news": true, "latest": true, "official": true, "release": true, "releases": true, "released": true,
	"launch": true, "launches": true, "update": true, "updates": true, "version": true, "model": true, "ai": true,
	"inc": true, "ltd": true, "com": true, "www": true, "report": true, "says": true, "announces": true, "announced": true,
}

type clusterFeat struct {
	tokens   map[string]bool
	anchors  map[string]bool
	versions map[string]bool
	norm     string
}

func cleanClusterHeadline(s string) string {
	cleaned := strings.TrimSpace(StripNUL(s))
	for _, sep := range []string{" | ", " - ", " — ", " – ", "_"} {
		if idx := strings.LastIndex(cleaned, sep); idx > 0 {
			prefix := strings.TrimSpace(cleaned[:idx])
			if len([]rune(prefix)) >= 6 {
				cleaned = prefix
				break
			}
		}
	}
	return cleaned
}

func normalizeTitleText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(StripNUL(s)) {
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func extractClusterFeat(title string) clusterFeat {
	headline := cleanClusterHeadline(title)
	lower := strings.ToLower(headline)
	cf := clusterFeat{
		tokens:   map[string]bool{},
		anchors:  map[string]bool{},
		versions: map[string]bool{},
		norm:     normalizeTitleText(headline),
	}
	for _, w := range asciiWordPattern.FindAllString(lower, -1) {
		if len(w) >= 2 && !genericSearchWords[w] {
			cf.tokens["w:"+w] = true
			cf.anchors["w:"+w] = true
		}
	}
	for _, v := range versionNumPattern.FindAllString(lower, -1) {
		cf.versions["v:"+v] = true
	}
	for _, m := range quotedTitlePattern.FindAllStringSubmatch(headline, -1) {
		if len(m) > 1 {
			q := normalizeTitleText(m[1])
			if len([]rune(q)) >= 2 {
				cf.anchors["q:"+q] = true
			}
		}
	}
	var cjk []rune
	flush := func() {
		if len(cjk) == 1 {
			cf.tokens["c:"+string(cjk)] = true
		} else {
			for i := 0; i+1 < len(cjk); i++ {
				cf.tokens["c:"+string(cjk[i:i+2])] = true
			}
		}
		cjk = cjk[:0]
	}
	for _, r := range lower {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			cjk = append(cjk, r)
		} else {
			flush()
		}
	}
	flush()
	return cf
}

func mapOverlapRatio(a, b map[string]bool) (int, float64) {
	if len(a) == 0 || len(b) == 0 {
		return 0, 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	minN := len(a)
	if len(b) < minN {
		minN = len(b)
	}
	return inter, float64(inter) / float64(minN)
}

func setsDisjoint(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return false
		}
	}
	return true
}

func titlesSimilar(a, b clusterFeat) bool {
	if a.norm == "" || b.norm == "" {
		return false
	}
	if a.norm == b.norm {
		return true
	}
	// Distinct decimal versions (e.g. 4.0 vs 4.1) are treated as separate events.
	if len(a.versions) > 0 && len(b.versions) > 0 && setsDisjoint(a.versions, b.versions) {
		return false
	}
	// Entity anchors (model/company names, quoted work titles) must not contradict each other.
	if len(a.anchors) > 0 && len(b.anchors) > 0 {
		inter, ratio := mapOverlapRatio(a.anchors, b.anchors)
		if inter == 0 || ratio < 0.5 {
			return false
		}
	}
	na, nb := a.norm, b.norm
	la, lb := len([]rune(na)), len([]rune(nb))
	if la > lb {
		na, nb = nb, na
		la, lb = lb, la
	}
	if strings.Contains(nb, na) && float64(la)/float64(lb) >= 0.7 {
		return true
	}
	if len(a.tokens) < 3 || len(b.tokens) < 3 {
		return false
	}
	inter, ratio := mapOverlapRatio(a.tokens, b.tokens)
	if len(a.anchors) == 0 || len(b.anchors) == 0 {
		return inter >= 4 && ratio >= 0.8
	}
	return inter >= 3 && ratio >= 0.7
}

func clusterCandidates(items []model.Candidate) [][]model.Candidate {
	ordered := append([]model.Candidate(nil), items...)
	rankCandidates(ordered)
	n := len(ordered)
	if n == 0 {
		return nil
	}
	feats := make([]clusterFeat, n)
	for i, c := range ordered {
		feats[i] = extractClusterFeat(c.Title)
	}
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if titlesSimilar(feats[i], feats[j]) {
				ri, rj := find(i), find(j)
				if ri != rj {
					if ri < rj {
						parent[rj] = ri
					} else {
						parent[ri] = rj
					}
				}
			}
		}
	}
	byRoot := map[int][]model.Candidate{}
	rootOrder := []int{}
	for i := 0; i < n; i++ {
		r := find(i)
		if _, ok := byRoot[r]; !ok {
			rootOrder = append(rootOrder, r)
		}
		byRoot[r] = append(byRoot[r], ordered[i])
	}
	clusters := make([][]model.Candidate, 0, len(rootOrder))
	for _, r := range rootOrder {
		clusters = append(clusters, byRoot[r])
	}
	sort.SliceStable(clusters, func(i, j int) bool {
		return candidatesBetter(clusters[i][0], clusters[j][0])
	})
	return clusters
}

func candidatesBetter(a, b model.Candidate) bool {
	if a.RRFScore != b.RRFScore {
		return a.RRFScore > b.RRFScore
	}
	if a.HitCount != b.HitCount {
		return a.HitCount > b.HitCount
	}
	if a.Score != nil && b.Score != nil && *a.Score != *b.Score {
		return *a.Score > *b.Score
	}
	if a.PublishedAt != nil && b.PublishedAt != nil && !a.PublishedAt.Equal(*b.PublishedAt) {
		return a.PublishedAt.After(*b.PublishedAt)
	}
	return a.ID < b.ID
}

func diverseOrder(items []model.Candidate, limit int) []model.Candidate {
	if limit <= 0 || limit > len(items) {
		limit = len(items)
	}
	clusters := clusterCandidates(items)
	out := make([]model.Candidate, 0, limit)
	for round := 0; len(out) < limit; round++ {
		added := false
		for _, cl := range clusters {
			if round < len(cl) {
				out = append(out, cl[round])
				added = true
				if len(out) >= limit {
					break
				}
			}
		}
		if !added {
			break
		}
	}
	return out
}

func diverseFetchIDs(pending []model.Candidate, budget int) []string {
	if budget <= 0 || len(pending) == 0 {
		return nil
	}
	if budget > len(pending) {
		budget = len(pending)
	}
	clusters := clusterCandidates(pending)
	domainCap := budget / 6
	if domainCap < 2 {
		domainCap = 2
	}
	picked := map[string]bool{}
	domainCounts := map[string]int{}
	ids := make([]string, 0, budget)

	add := func(c model.Candidate) {
		if !picked[c.ID] && len(ids) < budget {
			picked[c.ID] = true
			d := strings.ToLower(HostFromURL(c.URL))
			domainCounts[d]++
			ids = append(ids, c.ID)
		}
	}

	deferred := []model.Candidate{}
	for _, cl := range clusters {
		if len(ids) >= budget {
			break
		}
		if len(cl) == 0 {
			continue
		}
		c := cl[0]
		d := strings.ToLower(HostFromURL(c.URL))
		if d != "" && domainCounts[d] >= domainCap {
			deferred = append(deferred, c)
			continue
		}
		add(c)
	}
	allRest := append([]model.Candidate(nil), deferred...)
	for _, cl := range clusters {
		for i := 1; i < len(cl); i++ {
			allRest = append(allRest, cl[i])
		}
	}
	allRest = append(allRest, pending...)
	rankCandidates(allRest)
	for _, c := range allRest {
		if len(ids) >= budget {
			break
		}
		if !picked[c.ID] {
			add(c)
		}
	}
	return ids
}
