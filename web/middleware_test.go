package web

import (
	"strings"
	"testing"
)

func TestContentSecurityPolicy(t *testing.T) {
	got := contentSecurityPolicy(CSPSources{})
	for _, want := range []string{"default-src 'self';", "script-src 'self';", "connect-src 'self';", "form-action 'self';", "img-src 'self' data: blob:;"} {
		if !strings.Contains(got, want) {
			t.Errorf("policy lacks %q:\n%s", want, got)
		}
	}
	for _, dontWant := range []string{"'unsafe-inline'", "'unsafe-eval'", "https:"} {
		if strings.Contains(got, dontWant) {
			t.Errorf("policy has %q:\n%s", dontWant, got)
		}
	}
	more := CSPSources{Script: []string{"https://js.example"}}
	more.Add(CSPSources{FormAction: []string{"https://signin.example"}})
	got = contentSecurityPolicy(more)
	for _, want := range []string{"script-src 'self' https://js.example;", "form-action 'self' https://signin.example;"} {
		if !strings.Contains(got, want) {
			t.Errorf("policy lacks an extension's %q:\n%s", want, got)
		}
	}
}
