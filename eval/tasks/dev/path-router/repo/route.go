// Package route is a small HTTP path router for net/http handlers.
package route

import (
	"errors"
	"fmt"
	"net/http"
)

// Params holds the values a pattern captured from the request path, keyed by
// the name of the capture.
type Params map[string]string

// Handler replies to a request matched by a pattern. params holds the captures
// of the matched pattern and is never nil.
type Handler func(w http.ResponseWriter, r *http.Request, params Params)

// Router routes requests to handlers by path and method.
type Router struct {
	routes map[string]map[string]Handler
}

// New returns an empty Router.
func New() *Router {
	return &Router{routes: make(map[string]map[string]Handler)}
}

// Handle registers h for pattern and methods. It returns an error when the
// pattern is invalid, when h is nil, when no method is given, or when the
// pattern is already registered for one of the methods.
func (rt *Router) Handle(pattern string, h Handler, methods ...string) error {
	if err := parsePattern(pattern); err != nil {
		return err
	}
	if h == nil {
		return errors.New("route: nil handler")
	}
	if len(methods) == 0 {
		return errors.New("route: no method")
	}
	handlers := rt.routes[pattern]
	if handlers == nil {
		handlers = make(map[string]Handler)
		rt.routes[pattern] = handlers
	}
	for _, method := range methods {
		if method == "" {
			return errors.New("route: empty method")
		}
		if _, ok := handlers[method]; ok {
			return fmt.Errorf("route: pattern %q is already registered for %s", pattern, method)
		}
		handlers[method] = h
	}
	return nil
}

// ServeHTTP routes the request to the handler registered for its path and
// method.
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	handlers, ok := rt.routes[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h, ok := handlers[r.Method]
	if !ok {
		w.Header().Set("Allow", allowHeader(handlers))
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	h(w, r, Params{})
}
