package sicoes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCareersParsesCommonResponseShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":7,"name":"Ingeniería"},{"career":"Medicina"}]}`))
	}))
	defer server.Close()

	api := New(server.URL, "/api/careers", "/api/sicoes", time.Second)
	careers, err := api.Careers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(careers) != 2 || careers[0].ID != "7" || careers[0].Name != "Ingeniería" {
		t.Fatalf("unexpected careers: %#v", careers)
	}
}

func TestOpportunitiesParsesWrappedList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"convocatorias":[{"id":"X"}]}`))
	}))
	defer server.Close()

	api := New(server.URL, "/careers", "/api/sicoes", time.Second)
	notices, err := api.Opportunities(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(notices) != 1 || notices[0]["id"] != "X" {
		t.Fatalf("unexpected notices: %#v", notices)
	}
}
