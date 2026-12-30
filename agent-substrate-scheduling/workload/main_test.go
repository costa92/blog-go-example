package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func do(t *testing.T, h http.Handler, method, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	b, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Code, string(b)
}

func TestStepCounts(t *testing.T) {
	h := newHandler()
	for _, want := range []string{"1", "2", "3"} {
		if _, got := do(t, h, "POST", "/step"); got != want {
			t.Fatalf("step = %q，期望 %q", got, want)
		}
	}
}

func TestAllocSumMatches(t *testing.T) {
	h := newHandler()
	_, alloc := do(t, h, "POST", "/alloc?mb=2")
	if _, sum := do(t, h, "GET", "/sum"); sum != alloc {
		t.Fatalf("sum = %q，alloc = %q", sum, alloc)
	}
}

func TestAllocRejectsBadSize(t *testing.T) {
	for _, q := range []string{"", "?mb=-1", "?mb=4096", "?mb=x"} {
		if code, _ := do(t, newHandler(), "POST", "/alloc"+q); code != http.StatusBadRequest {
			t.Errorf("alloc%s 返回 %d", q, code)
		}
	}
}
