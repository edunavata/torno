# rename

A small module with four packages that share one options struct.

| Package | Type | Purpose |
| --- | --- | --- |
| `internal/config` | `ClientOptions` | options shared by every client |
| `internal/client` | `Client` | talks to the backend |
| `internal/store` | `Store` | persists records |
| `internal/cache` | `Cache` | caches responses |

The options are created with `config.Default()` and passed to `client.New`,
`store.Open` and `cache.New`.
