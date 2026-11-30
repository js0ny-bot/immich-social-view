package fakeimmich

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

// SpecVersion is the Immich release whose OpenAPI spec is embedded.
const SpecVersion = "v3.4.2"

//go:embed openapi/immich-openapi-specs-v3.4.2.json.gz
var specGz []byte

// LoadSpec parses the embedded Immich OpenAPI document.
func LoadSpec() (*openapi3.T, error) {
	zr, err := gzip.NewReader(bytes.NewReader(specGz))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	l := openapi3.NewLoader()
	doc, err := l.LoadFromData(raw)
	if err != nil {
		return nil, err
	}
	// The spec declares a relative server "/api"; match any host.
	doc.Servers = openapi3.Servers{{URL: "/api"}}
	// Immich's spec sets `in: header` on its http/bearer scheme, which is
	// invalid OpenAPI and makes kin-openapi refuse the whole document.
	for _, ref := range doc.Components.SecuritySchemes {
		if ref.Value != nil && ref.Value.Type == "http" {
			ref.Value.In = ""
		}
	}
	return doc, nil
}

// Conformance wraps a handler and checks every request against, and every
// JSON response for conformance with, the real Immich OpenAPI spec. Both
// the app's client (requests) and the fake (responses) are thereby held to
// the published API. Violations are collected, not fatal.
type Conformance struct {
	next   http.Handler
	router routers.Router

	mu         sync.Mutex
	violations []string
}

func NewConformance(next http.Handler) (*Conformance, error) {
	doc, err := LoadSpec()
	if err != nil {
		return nil, err
	}
	r, err := legacy.NewRouter(doc)
	if err != nil {
		return nil, err
	}
	return &Conformance{next: next, router: r}, nil
}

func (c *Conformance) Violations() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.violations...)
}

func (c *Conformance) fail(format string, args ...any) {
	c.mu.Lock()
	c.violations = append(c.violations, fmt.Sprintf(format, args...))
	c.mu.Unlock()
}

func noAuth(context.Context, *openapi3filter.AuthenticationInput) error { return nil }

func (c *Conformance) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The router needs an absolute-looking URL; legacy router ignores host.
	route, params, err := c.router.FindRoute(r)
	if err != nil {
		c.fail("%s %s: no such operation in Immich %s spec: %v", r.Method, r.URL.Path, SpecVersion, err)
		c.next.ServeHTTP(w, r)
		return
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	in := &openapi3filter.RequestValidationInput{
		Request: r, PathParams: params, Route: route,
		Options: &openapi3filter.Options{AuthenticationFunc: noAuth, MultiError: true},
	}
	if err := openapi3filter.ValidateRequest(r.Context(), in); err != nil {
		c.fail("request %s %s does not match spec: %v", r.Method, r.URL.Path, err)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	rec := httptest.NewRecorder()
	c.next.ServeHTTP(rec, r)
	res := rec.Result()
	respBody := rec.Body.Bytes()
	// Only successful JSON bodies are checked; binary endpoints declare
	// application/octet-stream and errors are not described by the spec.
	if res.StatusCode/100 == 2 && isJSON(res.Header.Get("Content-Type")) {
		out := &openapi3filter.ResponseValidationInput{
			RequestValidationInput: in,
			Status:                 res.StatusCode,
			Header:                 res.Header,
			Options:                &openapi3filter.Options{MultiError: true, IncludeResponseStatus: true},
		}
		out.SetBodyBytes(respBody)
		if err := openapi3filter.ValidateResponse(r.Context(), out); err != nil {
			c.fail("response to %s %s does not match spec: %v", r.Method, r.URL.Path, err)
		}
	}
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	w.Write(respBody)
}

func isJSON(ct string) bool {
	return len(ct) >= 16 && ct[:16] == "application/json"
}
