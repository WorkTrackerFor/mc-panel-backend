package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedIndexServed(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "MC Panel") {
		t.Fatal("embedded index missing app title")
	}
}
