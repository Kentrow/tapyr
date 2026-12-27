package sim

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kentrow/tapyr/internal/clock"
	"github.com/kentrow/tapyr/internal/config"
)

// The answer over a limit is the one declared in sim.yaml, for APIs that do
// not answer 429.
func TestRateLimitedAnswer(t *testing.T) {
	tests := []struct {
		name       string
		sim        string
		status     int
		retryAfter string
		body       string
	}{
		{name: "default", status: 429, retryAfter: "60", body: `{"error":"rate limited","reason":"quota_exhausted"}`},
		{
			name: "declared", sim: "  rateLimited: { status: 403, retryAfter: false, body: { message: rate limit exceeded } }\n",
			status: 403, body: `{"message":"rate limit exceeded"}`,
		},
		{name: "status alone", sim: "  rateLimited: { status: 200 }\n", status: 200, retryAfter: "60", body: `{"error":"rate limited","reason":"quota_exhausted"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := pkg(t, "{ type: none }", tt.sim+"  headers: { X-Remaining: \"limit:calls.remaining\" }\n  routes: [{ path: /a, response: { file: a.json } }]\n",
				map[string]string{"sim/a.json": "[]"})
			p.Provider.Spec.Limits = []config.Limit{{Name: "calls", Type: config.LimitQuota, Max: &config.IntOrAuto{Value: 1}, Window: &config.Window{Period: "minute"}}}
			p.Provider.Spec.Errors.RateLimited = &config.RateLimitedErrors{When: "response.status != 429"}
			s, err := New(p, Options{Clock: clock.NewFake(midnight)})
			if err != nil {
				t.Fatal(err)
			}
			if rec := call(s, "/a"); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
				t.Fatalf("first request: %d %s", rec.Code, rec.Body)
			}
			rec := call(s, "/a")
			if got := strings.TrimSpace(rec.Body.String()); rec.Code != tt.status || got != tt.body {
				t.Errorf("answer = %d %s, want %d %s", rec.Code, got, tt.status, tt.body)
			}
			if got := rec.Header().Get("Retry-After"); got != tt.retryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.retryAfter)
			}
			if got := rec.Header().Get("X-Remaining"); got != "0" {
				t.Errorf("X-Remaining = %q, want 0", got)
			}
		})
	}
}
