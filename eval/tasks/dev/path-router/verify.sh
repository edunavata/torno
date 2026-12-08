#!/usr/bin/env bash
# Hidden checks for the path-router scenario.
# Runs in the directory that holds the candidate's module.
set -euo pipefail

cat > route_hidden_test.go <<'EOF'
package route

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hrRecord is a Handler that records how it was called.
type hrRecord struct {
	calls  int
	params Params
	path   string
	method string
}

// handler returns a Handler that records the call and answers 200.
func (rec *hrRecord) handler() Handler {
	return func(w http.ResponseWriter, r *http.Request, params Params) {
		rec.calls++
		rec.params = params
		rec.path = r.URL.Path
		rec.method = r.Method
		w.WriteHeader(http.StatusOK)
	}
}

// hrRegister registers h for pattern and methods and fails the test on error.
func hrRegister(t *testing.T, rt *Router, pattern string, h Handler, methods ...string) {
	t.Helper()
	if err := rt.Handle(pattern, h, methods...); err != nil {
		t.Fatalf("Handle(%q, %v): %v, want no error", pattern, methods, err)
	}
}

// hrServe sends one request through rt.
func hrServe(rt *Router, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	rt.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// hrWantParams compares the captured params with the wanted ones.
func hrWantParams(t *testing.T, got Params, want map[string]string) {
	t.Helper()
	if got == nil {
		t.Fatal("params is nil, want a map")
	}
	if len(got) != len(want) {
		t.Fatalf("params = %v, want %v", got, want)
	}
	for name, value := range want {
		if got[name] != value {
			t.Fatalf("params = %v, want %v", got, want)
		}
	}
}

// TestHiddenStaticPaths checks that a literal pattern matches exactly the path
// it names, byte by byte.
func TestHiddenStaticPaths(t *testing.T) {
	tests := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/", "/", true},
		{"/", "/a", false},
		{"/about", "/about", true},
		{"/about", "/contact", false},
		{"/About", "/about", false},
		{"/api/users", "/api/users", true},
		{"/api", "/api/users", false},
		{"/api/users", "/api", false},
		{"/a", "/a/", false},
		{"/a/b", "/a//b", false},
		{"/a/b", "/a/b/c", false},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+" "+tt.path, func(t *testing.T) {
			rt := New()
			rec := &hrRecord{}
			hrRegister(t, rt, tt.pattern, rec.handler(), "GET")

			res := hrServe(rt, "GET", tt.path)
			if got := res.Code == http.StatusOK; got != tt.want {
				t.Fatalf("GET %s = %d, want matched = %v", tt.path, res.Code, tt.want)
			}
			if tt.want && rec.calls != 1 {
				t.Fatalf("the handler was called %d times, want 1", rec.calls)
			}
			if !tt.want && rec.calls != 0 {
				t.Fatalf("the handler was called %d times, want 0", rec.calls)
			}
		})
	}
}

// TestHiddenParams checks ":name" segments and the params of the handler.
func TestHiddenParams(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		path    string
		want    map[string]string
		ok      bool
	}{
		{"one param", "/users/:id", "/users/42", map[string]string{"id": "42"}, true},
		{"a param does not match an empty segment", "/users/:id", "/users/", nil, false},
		{"a param needs a segment", "/users/:id", "/users", nil, false},
		{"a param matches one segment only", "/users/:id", "/users/42/books", nil, false},
		{"dots are part of the value", "/files/:name", "/files/a.txt", map[string]string{"name": "a.txt"}, true},
		{"two params", "/users/:id/books/:book", "/users/7/books/9", map[string]string{"id": "7", "book": "9"}, true},
		{"two params that do not match", "/users/:id/books/:book", "/users/7/authors/9", nil, false},
		{"a param at the root", "/:page", "/about", map[string]string{"page": "about"}, true},
		{"a param does not match the root", "/:page", "/", nil, false},
		{"no capture", "/about", "/about", map[string]string{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := New()
			rec := &hrRecord{}
			hrRegister(t, rt, tt.pattern, rec.handler(), "GET")

			res := hrServe(rt, "GET", tt.path)
			if !tt.ok {
				if res.Code != http.StatusNotFound {
					t.Fatalf("GET %s = %d, want 404", tt.path, res.Code)
				}
				if rec.calls != 0 {
					t.Fatalf("the handler was called %d times, want 0", rec.calls)
				}
				return
			}
			if res.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", tt.path, res.Code)
			}
			if rec.calls != 1 {
				t.Fatalf("the handler was called %d times, want 1", rec.calls)
			}
			hrWantParams(t, rec.params, tt.want)
			if rec.path != tt.path {
				t.Fatalf("the handler saw path %q, want %q", rec.path, tt.path)
			}
			if rec.method != "GET" {
				t.Fatalf("the handler saw method %q, want GET", rec.method)
			}
		})
	}
}

// TestHiddenWildcard checks the trailing "*name" segment.
func TestHiddenWildcard(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		path    string
		want    map[string]string
		ok      bool
	}{
		{"one segment", "/files/*path", "/files/a", map[string]string{"path": "a"}, true},
		{"several segments", "/files/*path", "/files/a/b", map[string]string{"path": "a/b"}, true},
		{"a trailing slash is kept", "/files/*path", "/files/a/", map[string]string{"path": "a/"}, true},
		{"an empty rest does not match", "/files/*path", "/files/", nil, false},
		{"no rest at all does not match", "/files/*path", "/files", nil, false},
		{"after a param", "/:dir/*rest", "/src/main.go", map[string]string{"dir": "src", "rest": "main.go"}, true},
		{"after a param, deeper", "/:dir/*rest", "/src/a/b/c", map[string]string{"dir": "src", "rest": "a/b/c"}, true},
		{"the prefix of the wildcard is needed", "/:dir/*rest", "/src", nil, false},
		{"a wildcard at the root", "/*rest", "/a/b", map[string]string{"rest": "a/b"}, true},
		{"a wildcard at the root does not match the root", "/*rest", "/", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := New()
			rec := &hrRecord{}
			hrRegister(t, rt, tt.pattern, rec.handler(), "GET")

			res := hrServe(rt, "GET", tt.path)
			if !tt.ok {
				if res.Code != http.StatusNotFound {
					t.Fatalf("GET %s = %d, want 404", tt.path, res.Code)
				}
				return
			}
			if res.Code != http.StatusOK {
				t.Fatalf("GET %s = %d, want 200", tt.path, res.Code)
			}
			hrWantParams(t, rec.params, tt.want)
		})
	}
}

// TestHiddenPriority checks that the most specific route wins, whatever the
// registration order was.
func TestHiddenPriority(t *testing.T) {
	orders := map[string][]string{
		"literal first": {"/files/static", "/files/:name", "/files/*rest"},
		"param first":   {"/files/:name", "/files/static", "/files/*rest"},
		"wildcard first": {
			"/files/*rest",
			"/files/:name",
			"/files/static",
		},
	}
	tests := []struct {
		path string
		want string
	}{
		{"/files/static", "/files/static"},
		{"/files/other", "/files/:name"},
		{"/files/a/b", "/files/*rest"},
	}
	for name, patterns := range orders {
		t.Run(name, func(t *testing.T) {
			rt := New()
			recs := map[string]*hrRecord{}
			for _, pattern := range patterns {
				rec := &hrRecord{}
				recs[pattern] = rec
				hrRegister(t, rt, pattern, rec.handler(), "GET")
			}
			for _, tt := range tests {
				for _, rec := range recs {
					rec.calls = 0
				}
				res := hrServe(rt, "GET", tt.path)
				if res.Code != http.StatusOK {
					t.Fatalf("GET %s = %d, want 200", tt.path, res.Code)
				}
				if recs[tt.want].calls != 1 {
					t.Fatalf("GET %s did not reach %s", tt.path, tt.want)
				}
				total := 0
				for _, rec := range recs {
					total += rec.calls
				}
				if total != 1 {
					t.Fatalf("GET %s reached %d handlers, want 1", tt.path, total)
				}
			}
		})
	}
}

// TestHiddenPriorityDeeper checks the priority below a param.
func TestHiddenPriorityDeeper(t *testing.T) {
	rt := New()
	static := &hrRecord{}
	param := &hrRecord{}
	wildcard := &hrRecord{}
	hrRegister(t, rt, "/p/:a/*rest", wildcard.handler(), "GET")
	hrRegister(t, rt, "/p/:a/:b", param.handler(), "GET")
	hrRegister(t, rt, "/p/:a/end", static.handler(), "GET")

	tests := []struct {
		path string
		want *hrRecord
	}{
		{"/p/v/end", static},
		{"/p/v/other", param},
		{"/p/v/a/b", wildcard},
	}
	for _, tt := range tests {
		static.calls, param.calls, wildcard.calls = 0, 0, 0
		res := hrServe(rt, "GET", tt.path)
		if res.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", tt.path, res.Code)
		}
		if tt.want.calls != 1 {
			t.Fatalf("GET %s went to the wrong route", tt.path)
		}
	}
}

// TestHiddenMethodNotAllowed checks the 405 and the fixed order of Allow.
func TestHiddenMethodNotAllowed(t *testing.T) {
	tests := []struct {
		name   string
		routes []string // "METHOD /pattern", in registration order
		method string
		path   string
		want   int
		allow  string
	}{
		{"one method", []string{"GET /a"}, "POST", "/a", 405, "GET"},
		{"two methods", []string{"HEAD /a", "GET /a"}, "POST", "/a", 405, "GET, HEAD"},
		{
			"every fixed method",
			[]string{"TRACE /b", "OPTIONS /b", "DELETE /b", "PATCH /b", "PUT /b", "POST /b", "HEAD /b", "GET /b"},
			"BREW", "/b", 405, "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS, TRACE",
		},
		{"other methods come last", []string{"PURGE /c", "GET /c", "BREW /c"}, "POST", "/c", 405, "GET, BREW, PURGE"},
		{"no route at all", []string{"GET /d"}, "POST", "/e", 404, ""},
		{"a param path", []string{"GET /users/:id"}, "POST", "/users/7", 405, "GET"},
		{"a wildcard path", []string{"GET /files/*rest"}, "DELETE", "/files/a/b", 405, "GET"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := New()
			for _, entry := range tt.routes {
				method, pattern, _ := strings.Cut(entry, " ")
				hrRegister(t, rt, pattern, (&hrRecord{}).handler(), method)
			}
			res := hrServe(rt, tt.method, tt.path)
			if res.Code != tt.want {
				t.Fatalf("%s %s = %d, want %d", tt.method, tt.path, res.Code, tt.want)
			}
			if got := res.Header().Get("Allow"); got != tt.allow {
				t.Fatalf("Allow = %q, want %q", got, tt.allow)
			}
		})
	}
}

// TestHiddenExactMethodMatching checks that a method is not served by another
// one and that methods are matched as written.
func TestHiddenExactMethodMatching(t *testing.T) {
	rt := New()
	hrRegister(t, rt, "/a", (&hrRecord{}).handler(), "GET")

	res := hrServe(rt, "HEAD", "/a")
	if res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD /a = %d, want 405", res.Code)
	}
	if got := res.Header().Get("Allow"); got != "GET" {
		t.Fatalf("Allow = %q, want GET", got)
	}
	res = hrServe(rt, "get", "/a")
	if res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("get /a = %d, want 405", res.Code)
	}

	lower := New()
	rec := &hrRecord{}
	hrRegister(t, lower, "/b", rec.handler(), "get")
	if res := hrServe(lower, "get", "/b"); res.Code != http.StatusOK {
		t.Fatalf("get /b = %d, want 200", res.Code)
	}
	if res := hrServe(lower, "GET", "/b"); res.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /b = %d, want 405", res.Code)
	}
}

// TestHiddenTrailingSlashRedirect checks the redirect to the other form of a
// path and that it only happens when that form is registered.
func TestHiddenTrailingSlashRedirect(t *testing.T) {
	type reg struct {
		method   string
		patterns []string
	}
	tests := []struct {
		name     string
		regs     []reg
		request  string // "METHOD /path"
		want     int
		location string
	}{
		{"GET adds the slash", []reg{{"GET", []string{"/a/"}}}, "GET /a", 301, "/a/"},
		{"HEAD adds the slash", []reg{{"HEAD", []string{"/b/"}}}, "HEAD /b", 301, "/b/"},
		{"GET removes the slash", []reg{{"GET", []string{"/c"}}}, "GET /c/", 301, "/c"},
		{"POST is 308", []reg{{"POST", []string{"/d/"}}}, "POST /d", 308, "/d/"},
		{"PUT is 308", []reg{{"PUT", []string{"/e"}}}, "PUT /e/", 308, "/e"},
		{"DELETE is 308", []reg{{"DELETE", []string{"/f/"}}}, "DELETE /f", 308, "/f/"},
		{"OPTIONS is 308", []reg{{"OPTIONS", []string{"/g"}}}, "OPTIONS /g/", 308, "/g"},
		{"the query is kept", []reg{{"GET", []string{"/h/"}}}, "GET /h?x=1&y=2", 301, "/h/?x=1&y=2"},
		{"the other form has no route", []reg{{"GET", []string{"/i/"}}}, "GET /i/deeper", 404, ""},
		{"the other form has no route for the method", []reg{{"GET", []string{"/j/"}}}, "POST /j", 404, ""},
		{"an exact match wins", []reg{{"GET", []string{"/k", "/k/"}}}, "GET /k", 200, ""},
		{"the path itself wins", []reg{{"GET", []string{"/l/"}}}, "GET /l/", 200, ""},
		{"a 405 wins over the redirect", []reg{{"GET", []string{"/m/"}}}, "POST /m/", 405, ""},
		{"the 405 of a param path", []reg{{"GET", []string{"/n/:id"}}}, "POST /n/7", 405, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := New()
			for _, r := range tt.regs {
				for _, pattern := range r.patterns {
					hrRegister(t, rt, pattern, (&hrRecord{}).handler(), r.method)
				}
			}
			method, target, _ := strings.Cut(tt.request, " ")
			res := hrServe(rt, method, target)
			if res.Code != tt.want {
				t.Fatalf("%s = %d, want %d", tt.request, res.Code, tt.want)
			}
			if got := res.Header().Get("Location"); got != tt.location {
				t.Fatalf("%s: Location = %q, want %q", tt.request, got, tt.location)
			}
		})
	}
}

// TestHiddenConflicts checks that two patterns may not name the same capture
// position differently.
func TestHiddenConflicts(t *testing.T) {
	tests := []struct {
		name   string
		first  string
		second string
		want   bool // true: the second registration is an error
	}{
		{"different names at the same position", "/users/:id", "/users/:name", true},
		{"different names, deeper path", "/users/:id", "/users/:name/books", true},
		{"different names in a later segment", "/a/:id/b", "/a/:x/b", true},
		{"different names at the root", "/:a/x", "/:b/y", true},
		{"the same name is fine", "/users/:id", "/users/:id/books", false},
		{"another literal is another subtree", "/users/:id", "/accounts/:name", false},
		{"different literals after the capture", "/a/:id/b", "/a/:id/c", false},
		{"a param and a wildcard", "/files/:name", "/files/*rest", false},
		{"two wildcards", "/files/*a", "/files/*b", true},
		{"a literal and a param", "/a/b", "/a/:x", false},
		{"a capture in another branch", "/a/:id", "/b/:id", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := New()
			hrRegister(t, rt, tt.first, (&hrRecord{}).handler(), "GET")
			err := rt.Handle(tt.second, (&hrRecord{}).handler(), "GET")
			if tt.want && err == nil {
				t.Fatalf("Handle(%q) after %q: no error, want one", tt.second, tt.first)
			}
			if !tt.want && err != nil {
				t.Fatalf("Handle(%q) after %q: %v, want no error", tt.second, tt.first, err)
			}
		})
	}
}

// TestHiddenConflictsAcrossMethods checks that the conflicting-name check does
// not depend on the method.
func TestHiddenConflictsAcrossMethods(t *testing.T) {
	rt := New()
	hrRegister(t, rt, "/users/:id", (&hrRecord{}).handler(), "GET")
	if err := rt.Handle("/users/:name", (&hrRecord{}).handler(), "POST"); err == nil {
		t.Fatal("Handle of a conflicting pattern: no error, want one")
	}
}

// TestHiddenDuplicateRegistration checks that the same method of the same
// pattern is registered once.
func TestHiddenDuplicateRegistration(t *testing.T) {
	t.Run("across calls", func(t *testing.T) {
		rt := New()
		hrRegister(t, rt, "/a", (&hrRecord{}).handler(), "GET")
		if err := rt.Handle("/a", (&hrRecord{}).handler(), "GET"); err == nil {
			t.Fatal("Handle: no error, want one")
		}
	})
	t.Run("in one call", func(t *testing.T) {
		rt := New()
		if err := rt.Handle("/a", (&hrRecord{}).handler(), "GET", "GET"); err == nil {
			t.Fatal("Handle: no error, want one")
		}
	})
	t.Run("different methods", func(t *testing.T) {
		rt := New()
		get := &hrRecord{}
		post := &hrRecord{}
		hrRegister(t, rt, "/a", get.handler(), "GET")
		hrRegister(t, rt, "/a", post.handler(), "POST")
		if res := hrServe(rt, "GET", "/a"); res.Code != http.StatusOK || get.calls != 1 {
			t.Fatalf("GET /a did not reach the GET handler")
		}
		if res := hrServe(rt, "POST", "/a"); res.Code != http.StatusOK || post.calls != 1 {
			t.Fatalf("POST /a did not reach the POST handler")
		}
	})
	t.Run("several methods in one call", func(t *testing.T) {
		rt := New()
		rec := &hrRecord{}
		hrRegister(t, rt, "/a", rec.handler(), "GET", "POST")
		if res := hrServe(rt, "POST", "/a"); res.Code != http.StatusOK || rec.calls != 1 {
			t.Fatalf("POST /a did not reach the handler")
		}
	})
}

// TestHiddenPatternErrors checks the patterns Handle rejects and the ones it
// accepts.
func TestHiddenPatternErrors(t *testing.T) {
	invalid := []string{
		"",
		"a",
		"about",
		"//",
		"//a",
		"/a//b",
		"/:",
		"/a/:",
		"/a/*",
		"/a/*rest/b",
		"/a/:id.json",
		"/a/x:y",
		"/a/a*",
		"/a/:i*d",
		"/a/:id:x",
		"/:a/:a",
		"/a/*rest/:id",
	}
	for _, pattern := range invalid {
		t.Run("invalid "+pattern, func(t *testing.T) {
			rt := New()
			if err := rt.Handle(pattern, (&hrRecord{}).handler(), "GET"); err == nil {
				t.Fatalf("Handle(%q): no error, want one", pattern)
			}
			res := hrServe(rt, "GET", "/")
			if res.Code != http.StatusNotFound {
				t.Fatalf("the rejected pattern %q is routable", pattern)
			}
		})
	}

	valid := []string{
		"/",
		"/about",
		"/a/b",
		"/:id",
		"/:id/books/:book",
		"/files/*rest",
		"/:dir/*rest",
		"/a/b/c/d",
		"/:id_1/x",
		"/a/",
		"/:id/",
		"/a/b/",
	}
	for _, pattern := range valid {
		t.Run("valid "+pattern, func(t *testing.T) {
			rt := New()
			hrRegister(t, rt, pattern, (&hrRecord{}).handler(), "GET")
		})
	}
}

// TestHiddenHandleArguments checks the errors of Handle for a bad handler or
// bad methods.
func TestHiddenHandleArguments(t *testing.T) {
	rt := New()
	if err := rt.Handle("/a", nil, "GET"); err == nil {
		t.Fatal("Handle with a nil handler: no error, want one")
	}
	rec := &hrRecord{}
	if err := rt.Handle("/a", rec.handler()); err == nil {
		t.Fatal("Handle without a method: no error, want one")
	}
	if err := rt.Handle("/a", rec.handler(), ""); err == nil {
		t.Fatal("Handle with an empty method: no error, want one")
	}
	if err := rt.Handle("/a", rec.handler(), "GET"); err != nil {
		t.Fatalf("Handle: %v, want no error", err)
	}
}
EOF

go test ./...
