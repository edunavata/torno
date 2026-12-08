// Package route is a small HTTP path router for net/http handlers.
package route

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// Params holds the values a pattern captured from the request path, keyed by
// the name of the capture.
type Params map[string]string

// Handler replies to a request matched by a pattern. params holds the captures
// of the matched pattern and is never nil.
type Handler func(w http.ResponseWriter, r *http.Request, params Params)

// route is one registered pattern and its handlers.
type route struct {
	pattern  string
	segments []segment
	handlers map[string]Handler
}

// Router routes requests to handlers by path and method.
type Router struct {
	routes []*route
}

// New returns an empty Router.
func New() *Router {
	return &Router{}
}

// Handle registers h for pattern and methods. It returns an error when the
// pattern is invalid, when h is nil, when no method is given, when the pattern
// conflicts with a registered one, or when the pattern is already registered
// for one of the methods.
func (rt *Router) Handle(pattern string, h Handler, methods ...string) error {
	segs, err := parsePattern(pattern)
	if err != nil {
		return err
	}
	if h == nil {
		return errors.New("route: nil handler")
	}
	if len(methods) == 0 {
		return errors.New("route: no method")
	}
	seen := make(map[string]bool, len(methods))
	for _, method := range methods {
		if method == "" {
			return fmt.Errorf("route: pattern %q has an empty method", pattern)
		}
		if seen[method] {
			return fmt.Errorf("route: pattern %q was registered twice for %s", pattern, method)
		}
		seen[method] = true
	}
	for _, existing := range rt.routes {
		if existing.pattern == pattern {
			for _, method := range methods {
				if _, ok := existing.handlers[method]; ok {
					return fmt.Errorf("route: pattern %q is already registered for %s", pattern, method)
				}
			}
			for _, method := range methods {
				existing.handlers[method] = h
			}
			return nil
		}
		if conflicts(existing.segments, segs) {
			return fmt.Errorf("route: pattern %q conflicts with %q", pattern, existing.pattern)
		}
	}
	handlers := make(map[string]Handler, len(methods))
	for _, method := range methods {
		handlers[method] = h
	}
	rt.routes = append(rt.routes, &route{pattern: pattern, segments: segs, handlers: handlers})
	return nil
}

// ServeHTTP routes the request to the most specific matching route.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, params, ok := rt.lookup(r.Method, r.URL.Path); ok {
		h(w, r, params)
		return
	}
	if other, ok := otherForm(r.URL.Path); ok {
		if _, _, found := rt.lookup(r.Method, other); found {
			rt.redirect(w, r, other)
			return
		}
	}
	if methods := rt.methodsFor(r.URL.Path); len(methods) > 0 {
		w.Header().Set("Allow", allowHeader(methods))
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	http.NotFound(w, r)
}

// lookup returns the handler and the captures of the most specific route that
// matches path and method.
func (rt *Router) lookup(method, path string) (Handler, Params, bool) {
	segs := splitPath(path)
	var best *route
	var params Params
	for _, candidate := range rt.routes {
		if _, ok := candidate.handlers[method]; !ok {
			continue
		}
		p, ok := match(candidate.segments, segs)
		if !ok {
			continue
		}
		if best == nil || moreSpecific(candidate.segments, best.segments) {
			best, params = candidate, p
		}
	}
	if best == nil {
		return nil, nil, false
	}
	return best.handlers[method], params, true
}

// methodsFor returns every method registered for a pattern that matches path.
func (rt *Router) methodsFor(path string) []string {
	segs := splitPath(path)
	seen := make(map[string]bool)
	var methods []string
	for _, candidate := range rt.routes {
		if _, ok := match(candidate.segments, segs); !ok {
			continue
		}
		for method := range candidate.handlers {
			if !seen[method] {
				seen[method] = true
				methods = append(methods, method)
			}
		}
	}
	return methods
}

// redirect sends the request to the other form of its path.
func (rt *Router) redirect(w http.ResponseWriter, r *http.Request, other string) {
	code := http.StatusPermanentRedirect
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		code = http.StatusMovedPermanently
	}
	location := other
	if r.URL.RawQuery != "" {
		location += "?" + r.URL.RawQuery
	}
	w.Header().Set("Location", location)
	w.WriteHeader(code)
}

// methodOrder is the fixed order of the methods of the Allow header.
var methodOrder = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"}

// allowHeader lists methods in the fixed order, joined by ", ".
func allowHeader(methods []string) string {
	rank := make(map[string]int, len(methodOrder))
	for i, method := range methodOrder {
		rank[method] = i
	}
	sorted := append([]string(nil), methods...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, iKnown := rank[sorted[i]]
		rj, jKnown := rank[sorted[j]]
		switch {
		case iKnown && jKnown:
			return ri < rj
		case iKnown:
			return true
		case jKnown:
			return false
		default:
			return sorted[i] < sorted[j]
		}
	})
	return strings.Join(sorted, ", ")
}
