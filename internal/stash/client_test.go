package stash

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Khan/genqlient/graphql"
)

func TestPublicUrlHeaders(t *testing.T) {
	var host, proto, key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, proto, key = r.Host, r.Header.Get("X-Forwarded-Proto"), r.Header.Get("ApiKey")
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer srv.Close()

	for _, tc := range []struct{ public, host, proto string }{
		{"", srv.Listener.Addr().String(), ""},
		{"https://stash.example.org", "stash.example.org", "https"},
	} {
		client, err := NewClient(srv.URL, "k", tc.public)
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := client.MakeRequest(context.Background(), &graphql.Request{Query: "{x}"}, &graphql.Response{Data: &data}); err != nil {
			t.Fatal(err)
		}
		if host != tc.host || proto != tc.proto || key != "k" {
			t.Fatalf("public %q: host %q proto %q key %q", tc.public, host, proto, key)
		}
	}

	if _, err := NewClient(srv.URL, "", "stash.example.org"); err == nil {
		t.Fatal("public url without a scheme accepted")
	}
}
