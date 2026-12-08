# An HTTP path router with params, wildcards and method routing

`route.go` and `match.go` hold a small HTTP path router for `net/http`. Today
it matches exact paths only: `Handle` rejects a pattern that does not start
with `/`, `ServeHTTP` looks the request path up in a map, and `/users/42` is a
404 unless that exact string was registered. Complete it.

The exported API keeps its shape and its names; the hidden tests use them as
they are:

```go
type Params map[string]string

type Handler func(w http.ResponseWriter, r *http.Request, params Params)

func New() *Router
func (rt *Router) Handle(pattern string, h Handler, methods ...string) error
func (rt *Router) ServeHTTP(w http.ResponseWriter, r *http.Request)
```

`Router` may gain unexported fields. The hidden tests use `New`, `Handle` and
`ServeHTTP` and drive the router with `net/http/httptest`; they never look
inside `Router`.

## Patterns

A pattern starts with `/` and is split on `/` into segments. The root `/` has
no segments. A segment is one of:

- literal text, matched byte by byte, as it is written: `/api/users`;
- `:name`, one non-empty segment of the path, captured under `name`;
- `*name`, the rest of the path, captured under `name`.

The name of a capture holds one or more ASCII letters, digits or `_`.

A pattern may end with a trailing slash: `/a/` is a pattern whose last segment
is empty, and it matches only the path `/a/`. An empty segment anywhere else,
as in `//` or `/a//b`, is an error.

`Handle` returns an error, and registers nothing, when the pattern is invalid:

- the empty pattern, or one that does not start with `/`;
- an empty segment that is not the last one: `//`, `//a`, `/a//b`;
- a capture with a bad name, that is, an empty name or one with a character
  that is not a letter, a digit or `_`: `/:`, `/a/:`, `/a/*`, `/a/:id.json`,
  `/a/:i*d`, `/a/:id:x`;
- a segment that is neither text nor exactly one capture: `/a/x:y`, `/a/a*`;
- a wildcard that is not the last segment: `/a/*rest/b`, `/a/*rest/:id`;
- the same name twice in one pattern: `/:a/:a`.

Valid patterns: `/`, `/about`, `/a/b`, `/:id`, `/:id/books/:book`,
`/files/*rest`, `/:dir/*rest`, `/a/`.

## Matching

- Matching uses the path of the request as it is: no cleaning, no decoding,
  no normalising. `/a/` and `/a` are two different paths.
- A literal segment matches the same text, case included.
- `:name` matches exactly one segment, and that segment must not be empty, so
  `/users/:id` matches `/users/42` and not `/users`, `/users/` or
  `/users/42/books`.
- `*name` matches the rest of the path after its prefix. That rest must not be
  empty, so `/files/*path` matches `/files/a` and `/files/a/b` and not
  `/files` or `/files/`. The capture is the rest with its own slashes, so
  `/files/*path` on `/files/a/` captures `a/`.
- A pattern matches a path with the same number of segments, except that a
  trailing wildcard absorbs the ones that are left. `/` matches only `/`.
- The params map passed to the handler is never nil; it is empty when the
  pattern has no capture. Examples: `/users/:id/books/:book` on
  `/users/7/books/9` gives `{"id": "7", "book": "9"}`; `/:dir/*rest` on
  `/src/a/b` gives `{"dir": "src", "rest": "a/b"}`.

## The most specific match wins

When more than one pattern matches the path, the most specific one answers: at
the first segment where two candidates differ, a literal beats a `:name`,
which beats a `*name`. Registration order never matters. With
`/files/static`, `/files/:name` and `/files/*rest` registered, in any order:

- `/files/static` goes to `/files/static`;
- `/files/other` goes to `/files/:name`;
- `/files/a/b` goes to `/files/*rest`.

## Conflicting registrations

The router fixes the name of a capture at a position. Walk two patterns from
the first segment while both have a segment of the same kind: two equal
literals, two `:name`s, or two `*name`s. When the walk reaches a position
where both patterns have a capture and the names differ, the registration
fails with an error. A difference in kind, or two different literals, ends the
walk: those patterns live in different subtrees and cannot conflict. The check
does not depend on the method.

- `/users/:id` then `/users/:name` is an error; `/users/:id` then
  `/users/:name/books` is an error; `/:a/x` then `/:b/y` is an error.
- `/users/:id` then `/users/:id/books` is fine; `/users/:id` then
  `/accounts/:name` is fine; `/a/:id/b` then `/a/:id/c` is fine.
- `/files/:name` then `/files/*rest` is fine: a param and a wildcard are
  different kinds.
- `/files/*a` then `/files/*b` is an error.
- The same pattern with different names is not special: the check is the walk
  above, so `/a/b` then `/a/:x` is fine.

Registering the same method of the same pattern twice, in one call or in two,
is an error too. The same pattern for different methods is fine, in one call
or in several: `/a` for `GET` and for `POST` is one pattern with two methods.

## Methods

- `Handle` needs at least one method and rejects an empty method string and a
  nil handler.
- Methods are matched as they are written, case included: a `GET` route does
  not answer `HEAD` or `get`.
- Nothing is automatic: the router does not answer `OPTIONS` or `HEAD` for a
  `GET` route on its own.

## The response of an unmatched request

Resolution is a fixed order:

1. A route matches the path and the method: its handler runs with the params.
2. Otherwise, when the other form of the path matches a route for the method,
   the router redirects. The other form is the path with a trailing slash
   added or removed; the root `/` has no other form. The redirect is 301 for
   `GET` and `HEAD` and 308 for every other method, the other form goes in
   `Location`, and the query of the request is kept: `GET /a?x=1` is sent to
   `/a/?x=1`.
3. Otherwise, when any route matches the path for any method, the router
   answers 405 with an `Allow` header.
4. Otherwise, 404.

`Allow` lists every method registered for a pattern that matches the path,
each one once, in this fixed order: `GET`, `HEAD`, `POST`, `PUT`, `PATCH`,
`DELETE`, `OPTIONS`, `TRACE`. A method that is not in that list comes after
the listed ones, in byte order. The methods are joined with `", "`. Examples:
`GET, HEAD` and `GET, BREW, PURGE`.

Examples of the resolution order:

- `/a/` is registered for `GET`. `GET /a` is a 301 with `Location: /a/`.
  `POST /a` is a 404: nothing matches `/a`, and `/a/` has no `POST` route.
  `POST /a/` is a 405 with `Allow: GET`.
- `/b` is registered for `POST`. `POST /b/` is a 308 with `Location: /b`.
- `/c` and `/c/` are both registered for `GET`. `GET /c` is a 200, with no
  redirect.

Keep the module building with `go build ./...` and add no dependencies.
