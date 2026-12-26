package config

import "testing"

func TestServePlayerTerms(t *testing.T) {
	for _, c := range []struct {
		auth AuthConfig
		want bool
	}{
		{AuthConfig{}, false},
		{AuthConfig{PlayerTermsContact: "  "}, false},
		{AuthConfig{PlayerTermsContact: "operators@example.com"}, true},
		{AuthConfig{RequirePlayerTerms: true}, true},
	} {
		if got := c.auth.ServePlayerTerms(); got != c.want {
			t.Errorf("%+v: %v, want %v", c.auth, got, c.want)
		}
	}
}
