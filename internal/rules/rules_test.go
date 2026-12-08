package rules_test

import (
	"testing"

	"tv-windows/internal/model"
	"tv-windows/internal/rules"
)

func TestIsVideoFormatStateless(t *testing.T) {
	cases := map[string]bool{
		"https://cdn.example.com/a/b/movie.m3u8":                    true,
		"https://cdn.example.com/movie.mp4":                         true,
		"https://cdn.example.com/movie.mkv?x=1":                     true,
		"https://cdn.example.com/live/stream.flv":                   true,
		"https://cdn.example.com/page.html":                         false,
		"https://jx.example.com/?url=http://a.m3u8":                 false,
		"https://example.com/jump?url=https%3A%2F%2Fa.com%2Fx.m3u8": false,
		"magnet:?xt=urn:btih:abc":                                   false,
		"":                                                          false,
	}
	for in, want := range cases {
		if got := rules.IsVideoFormat(in); got != want {
			t.Errorf("IsVideoFormat(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestSetMatchByHost(t *testing.T) {
	set := rules.New([]*model.Rule{
		{Name: "a", Hosts: []string{"example.com"}, Regex: []string{"\\.m3u8"}},
		// Java joins host and inner host with a comma before matching, so an
		// anchored regex must tolerate the trailing separator.
		{Name: "b", Hosts: []string{`b\.test.*`}},
	})
	if got := set.Match("https://example.com/x/y"); got == nil || got.Name != "a" {
		t.Fatalf("match = %+v", got)
	}
	if got := set.Match("https://sub.example.com/x"); got == nil || got.Name != "a" {
		t.Fatalf("subdomain match = %+v", got)
	}
	if got := set.Match("https://b.test/x"); got == nil || got.Name != "b" {
		t.Fatalf("regex host match = %+v", got)
	}
	if got := set.Match("https://other.com/x"); got != nil {
		t.Fatalf("unexpected match: %+v", got)
	}
}

func TestSetMatchUsesURLParameter(t *testing.T) {
	set := rules.New([]*model.Rule{{Name: "inner", Hosts: []string{"inner.test"}}})
	if got := set.Match("https://jx.test/play?url=https://inner.test/a.m3u8"); got == nil || got.Name != "inner" {
		t.Fatalf("match = %+v", got)
	}
}

func TestSetRuleOverrides(t *testing.T) {
	// The rule's regex wins even when the generic sniffer would say no.
	set := rules.New([]*model.Rule{{
		Name:  "custom",
		Hosts: []string{"custom.test"},
		Regex: []string{"stream/"},
	}})
	if !set.IsVideoFormat("https://custom.test/stream/1234") {
		t.Fatal("rule regex should mark the url as playable")
	}
	// And its exclude wins even when the sniffer would say yes.
	set = rules.New([]*model.Rule{{
		Name:    "custom",
		Hosts:   []string{"custom.test"},
		Exclude: []string{"trailer"},
	}})
	if set.IsVideoFormat("https://custom.test/trailer/movie.m3u8") {
		t.Fatal("rule exclude should veto the url")
	}
}

func TestSetNilAndEmpty(t *testing.T) {
	var set *rules.Set
	if set.Match("https://a.test/x") != nil {
		t.Fatal("nil set should not match")
	}
	if set.IsVideoFormat("https://a.test/x.m3u8") {
		t.Fatal("nil set is not the stateless form")
	}
	if empty := rules.New(nil); empty.Match("https://a.test/x") != nil {
		t.Fatal("empty set should not match")
	}
}

func TestInvalidRegexIsSkipped(t *testing.T) {
	// Java logs and skips a PatternSyntaxException; Go's RE2 rejects
	// lookahead, so the bad expression must not break the whole set.
	set := rules.New([]*model.Rule{{
		Name:  "bad",
		Hosts: []string{"bad.test"},
		Regex: []string{"(?=a)", "\\.m3u8"},
	}})
	if !set.IsVideoFormat("https://bad.test/a.m3u8") {
		t.Fatal("valid regex after an invalid one should still apply")
	}
}
