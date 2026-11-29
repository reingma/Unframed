package lambdaurl

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
)

// echo reflects the request into the response so a round trip shows what
// the adapter delivered.
var echo = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	for k, v := range r.Header {
		w.Header()["X-Echo-"+k] = v
	}
	w.Header().Set("X-Method", r.Method)
	w.Header().Set("X-Path", r.URL.EscapedPath())
	w.Header().Set("X-Query", r.URL.RawQuery)
	w.Header().Set("X-Host", r.Host)
	w.WriteHeader(200 + len(body)%300)
	w.Write(body)
})

func randString(rng *rand.Rand, alphabet string, max int) string {
	b := make([]byte, rng.IntN(max+1))
	for i := range b {
		b[i] = alphabet[rng.IntN(len(alphabet))]
	}
	return string(b)
}

const token = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_"

func randomRequest(rng *rand.Rand) (events.LambdaFunctionURLRequest, []byte) {
	body := make([]byte, rng.IntN(512))
	for i := range body {
		body[i] = byte(rng.IntN(256))
	}
	query := url.Values{}
	for range rng.IntN(4) {
		query.Add(randString(rng, token, 6)+"k", randString(rng, token+" /?&=%", 8))
	}
	req := events.LambdaFunctionURLRequest{
		RawPath:         "/" + url.PathEscape(randString(rng, token+" %", 12)) + "/" + randString(rng, token, 6),
		RawQueryString:  query.Encode(),
		Headers:         map[string]string{},
		Body:            base64.StdEncoding.EncodeToString(body),
		IsBase64Encoded: true,
		RequestContext: events.LambdaFunctionURLRequestContext{
			DomainName: "go.invalid",
			HTTP:       events.LambdaFunctionURLRequestContextHTTPDescription{Method: []string{"GET", "POST", "PUT", "DELETE"}[rng.IntN(4)]},
		},
	}
	for range rng.IntN(5) {
		req.Headers["X-H"+randString(rng, "abcdefghij", 6)] = randString(rng, token+" ,;", 16)
	}
	return req, body
}

func TestRoundTripPreservesRequestAndResponse(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		req, body := randomRequest(rng)
		resp := Serve(t.Context(), echo, req)

		got := []byte(resp.Body)
		if resp.IsBase64Encoded {
			var err error
			if got, err = base64.StdEncoding.DecodeString(resp.Body); err != nil {
				t.Fatalf("case %d: response body: %v", i, err)
			}
		}
		if !bytes.Equal(got, body) || resp.StatusCode != 200+len(body)%300 {
			t.Fatalf("case %d: body or status changed: %d", i, resp.StatusCode)
		}
		want := map[string]string{
			"X-Method": req.RequestContext.HTTP.Method,
			"X-Path":   req.RawPath,
			"X-Query":  req.RawQueryString,
			"X-Host":   "go.invalid",
		}
		for k, v := range req.Headers {
			want["X-Echo-"+http.CanonicalHeaderKey(k)] = v
		}
		if !maps.Equal(resp.Headers, want) {
			t.Fatalf("case %d: headers\n got %v\nwant %v", i, resp.Headers, want)
		}
	}
}

func TestTextBodiesStayPlain(t *testing.T) {
	resp := Serve(t.Context(), echo, events.LambdaFunctionURLRequest{RawPath: "/", Body: `{"ok":"é"}`})
	if resp.IsBase64Encoded || resp.Body != `{"ok":"é"}` {
		t.Fatalf("got %+v", resp)
	}
}

func TestCookiesAndRepeatedHeaders(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Cookie", r.Header.Get("Cookie"))
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		w.Header().Add("Vary", "Accept")
		w.Header().Add("Vary", "Origin")
	})
	resp := Serve(t.Context(), h, events.LambdaFunctionURLRequest{RawPath: "/", Cookies: []string{"x=1", "y=2"}})
	if resp.Headers["X-Cookie"] != "x=1; y=2" || resp.Headers["Vary"] != "Accept, Origin" ||
		strings.Join(resp.Cookies, "|") != "a=1|b=2" || resp.Headers["Set-Cookie"] != "" {
		t.Fatalf("got %+v", resp)
	}
}

func TestDefaults(t *testing.T) {
	var gotMethod, gotPath string
	h := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { gotMethod, gotPath = r.Method, r.URL.Path })
	resp := Serve(t.Context(), h, events.LambdaFunctionURLRequest{})
	if resp.StatusCode != http.StatusOK || gotMethod != http.MethodGet || gotPath != "/" {
		t.Fatalf("status %d, %s %s", resp.StatusCode, gotMethod, gotPath)
	}
}

func TestMalformedRequestsAreBadRequests(t *testing.T) {
	called := false
	h := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	for _, req := range []events.LambdaFunctionURLRequest{
		{RawPath: "/", Body: "not base64!", IsBase64Encoded: true},
		{RawPath: "/", RequestContext: events.LambdaFunctionURLRequestContext{HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: "BAD METHOD"}}},
	} {
		if resp := Serve(t.Context(), h, req); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%+v: status %d", req, resp.StatusCode)
		}
	}
	if called {
		t.Fatal("handler ran for a malformed request")
	}
}

func TestContextReachesHandler(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != nil {
			w.WriteHeader(499)
		}
	})
	if resp := Serve(ctx, h, events.LambdaFunctionURLRequest{RawPath: "/"}); resp.StatusCode != 499 {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// FuzzServe checks that no event makes the adapter panic and that every
// response it builds is a valid HTTP status.
func FuzzServe(f *testing.F) {
	f.Add("/a", "q=1", "body", false, "GET")
	f.Add("", "", "%%%", true, "")
	f.Fuzz(func(t *testing.T, path, query, body string, b64 bool, method string) {
		req := events.LambdaFunctionURLRequest{RawPath: path, RawQueryString: query, Body: body, IsBase64Encoded: b64}
		req.RequestContext.HTTP.Method = method
		resp := Serve(t.Context(), echo, req)
		if resp.StatusCode < 100 || resp.StatusCode > 599 {
			t.Fatalf("status %d", resp.StatusCode)
		}
	})
}
