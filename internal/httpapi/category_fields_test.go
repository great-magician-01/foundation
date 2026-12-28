package httpapi

import "testing"

func TestCleanDomainListStrict(t *testing.T) {
	got, err := cleanDomainListStrict([]string{" https://Example.com/news ", "example.com", "sub.foo.co.jp"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 || got[0] != "example.com" || got[1] != "sub.foo.co.jp" {
		t.Fatalf("unexpected cleaned domains: %v", got)
	}
	if _, err := cleanDomainListStrict([]string{"not-a-domain"}); err == nil {
		t.Fatalf("expected invalid domain error")
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".example.com"
	}
	if _, err := cleanDomainListStrict(many); err == nil {
		t.Fatalf("expected max 50 domains limit error")
	}
}

func TestCleanLanguagesStrict(t *testing.T) {
	got, err := cleanLanguagesStrict([]string{"ZH", "ja", "zh"})
	if err != nil || len(got) != 2 || got[0] != "zh" || got[1] != "ja" {
		t.Fatalf("languages got=%v err=%v", got, err)
	}
	if _, err := cleanLanguagesStrict([]string{"zh-CN"}); err == nil {
		t.Fatalf("expected language format rejection")
	}
}
