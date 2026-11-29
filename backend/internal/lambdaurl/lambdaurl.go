// Package lambdaurl serves Lambda Function URL events with an http.Handler,
// so the same router runs under Lambda Invoke and net/http.
package lambdaurl

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-lambda-go/events"
)

// Serve runs handler on req and returns its response as a Function URL
// response. A request the adapter cannot represent gets a 400 response;
// handler errors are already HTTP responses, so Serve never fails the invoke.
func Serve(ctx context.Context, handler http.Handler, req events.LambdaFunctionURLRequest) events.LambdaFunctionURLResponse {
	r, ok := request(ctx, req)
	if !ok {
		return events.LambdaFunctionURLResponse{StatusCode: http.StatusBadRequest}
	}
	w := &responseWriter{header: http.Header{}}
	handler.ServeHTTP(w, r)
	return w.response()
}

func request(ctx context.Context, req events.LambdaFunctionURLRequest) (*http.Request, bool) {
	body := []byte(req.Body)
	if req.IsBase64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(req.Body)
		if err != nil {
			return nil, false
		}
		body = decoded
	}
	method := req.RequestContext.HTTP.Method
	if method == "" {
		method = http.MethodGet
	}
	path := req.RawPath
	if path == "" {
		path = "/"
	}
	target := path
	if req.RawQueryString != "" {
		target += "?" + req.RawQueryString
	}
	// ParseRequestURI reads a leading "//" as path, as a server does, not as
	// a host.
	u, err := url.ParseRequestURI(target)
	if err != nil {
		return nil, false
	}
	r, err := http.NewRequestWithContext(ctx, method, "/", bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	r.URL = u
	// Function URL events join repeated headers with commas, which is
	// equivalent for every header except Cookie, carried separately.
	for k, v := range req.Headers {
		r.Header.Set(k, v)
	}
	if len(req.Cookies) > 0 {
		r.Header.Set("Cookie", strings.Join(req.Cookies, "; "))
	}
	if req.RequestContext.DomainName != "" {
		r.Host = req.RequestContext.DomainName
	}
	r.RemoteAddr = req.RequestContext.HTTP.SourceIP
	r.RequestURI = target
	return r, true
}

type responseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}

func (w *responseWriter) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(p)
}

func (w *responseWriter) response() events.LambdaFunctionURLResponse {
	resp := events.LambdaFunctionURLResponse{StatusCode: w.status, Headers: map[string]string{}}
	if resp.StatusCode == 0 {
		resp.StatusCode = http.StatusOK
	}
	for k, v := range w.header {
		if k == "Set-Cookie" {
			resp.Cookies = v
			continue
		}
		resp.Headers[k] = strings.Join(v, ", ")
	}
	if utf8.Valid(w.body.Bytes()) {
		resp.Body = w.body.String()
	} else {
		resp.Body = base64.StdEncoding.EncodeToString(w.body.Bytes())
		resp.IsBase64Encoded = true
	}
	return resp
}
