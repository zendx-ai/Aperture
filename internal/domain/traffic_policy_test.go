package domain

import "testing"

func TestMinimalSSRDoesNotChangeOrdinaryLoading(t *testing.T) {
	opt := MinimalSSRPageLoading()
	opt.Rules = append([]ResourceRule{{Action: "allow", Resource: "fetch", Pattern: "https://www.google-analytics.com/kept"}}, opt.Rules...)
	policy, err := opt.Compile()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ kind, method, url, want string }{
		{"fetch", "GET", "https://www.google-analytics.com/g/collect", "block"},
		{"xhr", "GET", "https://region1.google-analytics.com/collect", "block"},
		{"fetch", "GET", "https://www.google-analytics.com/kept", "allow"},
		{"fetch", "GET", "https://notgoogle-analytics.com/data", "allow"},
		{"fetch", "GET", "https://example.test/analytics", "allow"},
		{"fetch", "POST", "https://www.google-analytics.com/collect", "allow"},
		{"document", "GET", "https://www.google-analytics.com/", "allow"},
	} {
		if got := policy.Decide(tc.kind, tc.method, tc.url, ""); got.Action != tc.want {
			t.Errorf("%s %s %s: got %s want %s", tc.kind, tc.method, tc.url, got.Action, tc.want)
		}
		if tc.want == "block" && !policy.Filters(tc.kind) {
			t.Errorf("%s missing from interception", tc.kind)
		}
	}
	if !(new(PageLoading)).Normal() || !(*PageLoading)(nil).Normal() {
		t.Fatal("ordinary loading changed")
	}
}
