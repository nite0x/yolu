package app

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAgentInstructionsAreApplicationScopedEvenWithEnvironmentHeader(t *testing.T) {
	a := testApp(t)
	if _, err := newEnvironmentHub(a); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("PUT", "http://localhost:4317/api/settings/agent-instructions", strings.NewReader(`{"enabled":true,"text":"One application preference","revision":0}`))
	request.Header.Set("X-CSRF-Token", a.token)
	request.Header.Set("X-Environment-ID", "not-a-connected-environment")
	response := httptest.NewRecorder()
	a.handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("global setting was routed to an execution environment: %d %s", response.Code, response.Body.String())
	}
	request = httptest.NewRequest("GET", "http://localhost:4317/api/settings/agent-instructions", nil)
	request.Header.Set("X-CSRF-Token", a.token)
	response = httptest.NewRecorder()
	a.handler().ServeHTTP(response, request)
	if response.Code != 200 || !strings.Contains(response.Body.String(), "One application preference") {
		t.Fatal(response.Body.String())
	}
}
