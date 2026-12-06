# Rename ClientOptions to Options everywhere

The module has four packages that share one exported type:
`config.ClientOptions`, defined in `internal/config/config.go` and used by
`internal/client`, `internal/store` and `internal/cache`.

Rename that type to `config.Options`, in every package, and update the places
that name it in prose:

- `internal/config/config.go`: the type definition, its doc comment, and
  `Default`.
- `internal/client`, `internal/store`, `internal/cache`: the field types and
  the constructor parameters that use `config.ClientOptions`.
- `README.md`: the table row that lists the type.

No file may still mention `ClientOptions` afterwards, not even in a comment.
The rest of the module must not change: the package names, the exported
functions (`config.Default`, `client.New`, `store.Open`, `cache.New`) and the
behaviour. Keep the whole module building with `go build ./...` and add no
dependencies.
