package collect

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kentrow/tapyr/internal/mapping"
)

func TestRateLimitedWhen(t *testing.T) {
	const (
		cato   = `response.body.?errors.orValue([]).exists(e, e.message.contains("rate limit"))`
		github = `response.status == 403 && response.headers[?"x-ratelimit-remaining"].orValue([""])[0] == "0"`
	)
	tests := []struct {
		name   string
		when   string
		status int
		header map[string]string
		body   string
		want   Class
		// limited is the verdict passed to the budget engine.
		limited bool
	}{
		{name: "error in a 200", when: cato, status: 200, body: `{"errors": [{"message": "rate limit for operation: x"}]}`, want: ClassRateLimited, limited: true},
		{name: "another error in a 200", when: cato, status: 200, body: `{"errors": [{"message": "unknown field"}]}`},
		{name: "data in a 200", when: cato, status: 200, body: `{"data": {}}`},
		{name: "exhausted 403", when: github, status: 403, header: map[string]string{"X-RateLimit-Remaining": "0"}, body: `{}`, want: ClassRateLimited, limited: true},
		{name: "missing permission", when: github, status: 403, header: map[string]string{"X-RateLimit-Remaining": "12"}, body: `{}`, want: ClassClient},
		{name: "403 without the header", when: github, status: 403, want: ClassClient},
		{name: "before authFailed", when: "response.status == 401", status: 401, want: ClassRateLimited, limited: true},
		{name: "statuses still match", when: "false", status: 429, want: ClassRateLimited},
		{name: "no expression", status: 403, body: `{}`, want: ClassClient},

		// An expression that fails counts as false.
		{name: "absent field", when: `response.body.error == "slow down"`, status: 200, body: `{}`},
		{name: "not a bool", when: "response.body", status: 200, body: `"true"`},
		{name: "empty body", when: cato, status: 200},
		{name: "body that is not JSON", when: cato, status: 200, body: "<html>", want: ClassDecode},
		{name: "error page that is not JSON", when: cato, status: 503, body: "<html>", want: ClassTransient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			}))
			defer srv.Close()
			job := newJob(t, srv.URL, nil)
			if tt.when != "" {
				job.RateLimited = compile(t, mapping.ContextResponse, tt.when, mapping.OutputBool)
			}
			rec := &recorder{}
			_, err := newExecutor(rec).Run(context.Background(), job, start, time.Time{})
			var got Class
			if ce, ok := errors.AsType[*Error](err); ok {
				got = ce.Class
			} else if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("class = %q, want %q (error %v)", got, tt.want, err)
			}
			if len(rec.outcomes) != 1 {
				t.Fatalf("%d outcomes, want 1", len(rec.outcomes))
			}
			if o := rec.outcomes[0]; o.RateLimited != tt.limited || o.Status != tt.status {
				t.Errorf("outcome = %+v, want limited %v, status %d", o, tt.limited, tt.status)
			}
		})
	}
}
