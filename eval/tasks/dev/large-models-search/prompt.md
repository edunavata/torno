# Let `torno models --search` match the alias too

`cmd/torno/models.go` implements `torno models`. Today `--search S` keeps only
the models whose id contains `S`, ignoring case. A person who knows a model by
its config alias (for example `glm-flash`) gets an empty list when the id does
not contain that text.

Change the search so that:

- a model is listed when its id **or** the config alias that points to it
  contains `S`, ignoring case;
- a model whose id matches is still listed whether it has an alias or not;
- the other filters (`--free`, `--max-price`, `--cache`, `--batch`) and the
  sort order stay as they are;
- the help text says so: both the `--search` line of `modelsUsage` and the
  description of the `search` flag mention the alias.

Keep the module building with `go build ./...` and add no dependencies.
