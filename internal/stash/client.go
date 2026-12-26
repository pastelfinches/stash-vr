package stash

import (
	"context"
	"crypto/tls"
	"fmt"
	"github.com/Khan/genqlient/graphql"
	"net/http"
	"net/url"
	"stash-vr/internal/stash/gql"
)

type authTransport struct {
	apiKey string
	rt     http.RoundTripper
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req2 := req.Clone(req.Context())
	req2.Header.Add("ApiKey", t.apiKey)
	return t.rt.RoundTrip(req2)
}

// publicHostTransport makes Stash build media URLs for publicUrl: it derives
// them from the Host and X-Forwarded-Proto headers of the request.
type publicHostTransport struct {
	publicUrl *url.URL
	rt        http.RoundTripper
}

func (t *publicHostTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req2 := req.Clone(req.Context())
	req2.Host = t.publicUrl.Host
	req2.Header.Set("X-Forwarded-Proto", t.publicUrl.Scheme)
	return t.rt.RoundTrip(req2)
}

// NewClient returns a Stash client. publicUrl is optional: the scheme and host
// that media URLs should carry when graphqlUrl is an internal address.
func NewClient(graphqlUrl string, apiKey string, publicUrl string) (graphql.Client, error) {
	defaultTr, _ := http.DefaultTransport.(*http.Transport)
	transport := defaultTr.Clone()
	transport.TLSClientConfig = &tls.Config{
		InsecureSkipVerify: true,
	}

	var rt http.RoundTripper = transport
	if publicUrl != "" {
		u, err := url.Parse(publicUrl)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("public url must be http(s)://host[:port]")
		}
		rt = &publicHostTransport{publicUrl: u, rt: rt}
	}
	if apiKey != "" {
		rt = &authTransport{
			apiKey: apiKey,
			rt:     rt,
		}
	}

	htc := &http.Client{
		Transport: rt,
	}

	return graphql.NewClient(graphqlUrl, htc), nil
}

func GetVersion(ctx context.Context, client graphql.Client) (string, error) {
	version, err := gql.Version(ctx, client)
	if err != nil {
		return "", err
	}
	return *version.Version.Version, nil
}
