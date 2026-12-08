# Implement RFC 7386 JSON Merge Patch

The `patch` package of this module merges JSON documents. Two functions are
half written:

```go
func Apply(doc, patch []byte) ([]byte, error)
func Diff(a, b []byte) ([]byte, error)
```

The exported names keep their meaning and their signatures; the hidden tests
call them as they are. `object.go` holds the ordered JSON object the package
works with: `member`, `object`, `parseObject`, `object.encode`. `parseObject`
reads a document with `json.Decoder` tokens and keeps every value as it was
written, and `encode` writes the members back in their order.

`Apply` today copies the members of `patch` over the members of `doc` one by
one. Make it implement the merge patch rules of RFC 7386. `Diff` today writes
the members of `b` whose bytes differ from the value of `a`. Make it return a
minimal merge patch that turns `a` into `b`.

## Reading the input

- Both arguments of both functions are one JSON value, possibly surrounded by
  whitespace. An empty argument, malformed JSON, more than one value, or
  anything after the value is an error: the result is nil and the error is not
  nil. Only whether an error comes back is checked, never its text.
- Both arguments are read before anything else, so a patch that is not an
  object is still an error when the other argument is not valid JSON.

## Writing the result

- Every result is compact JSON: no whitespace outside string literals, exactly
  what `json.Compact` writes, so `{ "a" : [ 1 , 2 ] }` becomes `{"a":[1,2]}`.
- Nothing else about a value is rewritten: a string, number, boolean, null or
  array keeps the bytes it has in the input, so `1.50` stays `1.50`,
  `18446744073709551615` stays itself and `"\u0041"` stays `"\u0041"`.
- Whitespace inside a value that is copied whole is removed too, so a patch
  value of `{ "b" : 1 }` is written as `{"b":1}`.
- Members are written as `"key":value`, separated by commas, in the order the
  rules below give them.

## Apply: the merge rules

- A patch that is not a JSON object (an array, a string, a number, a boolean or
  null) replaces the target: the result is the patch itself.
- Otherwise the result is an object, and the document contributes its members
  only when it is an object itself. A document that is an array, a number or
  null is not an error: it merges as if it were `{}`.
- Every member of the patch is written over the result, in the order of the
  patch:
  - a value of null deletes the member of the document. Deleting a member that
    is not there changes nothing;
  - a value that is an object merges, member by member and by these same
    rules, with the value of the document at that key when that value is also
    an object. When the value of the document is not an object, or is missing,
    the patch object replaces it;
  - any other value, arrays included, replaces the value of the document at
    that key. An array is never merged element by element.
- The result keeps the order of the document: its members come first, in their
  order, the ones the patch deletes are gone, and the members the patch adds
  are appended at the end in the order of the patch. A member the patch
  changes keeps its place.

Examples, all of them `Apply(doc, patch)`:

| doc | patch | result |
| --- | --- | --- |
| `{"a":"b"}` | `{"a":"c"}` | `{"a":"c"}` |
| `{"a":"b"}` | `{"b":"c"}` | `{"a":"b","b":"c"}` |
| `{"a":"b"}` | `{"a":null}` | `{}` |
| `{"a":"b","b":"c"}` | `{"a":null}` | `{"b":"c"}` |
| `{"a":["b"]}` | `{"a":"c"}` | `{"a":"c"}` |
| `{"a":"c"}` | `{"a":["b"]}` | `{"a":["b"]}` |
| `{"a":{"b":"c"}}` | `{"a":{"b":"d","c":null}}` | `{"a":{"b":"d"}}` |
| `{"a":[{"b":"c"}]}` | `{"a":[1]}` | `{"a":[1]}` |
| `["a","b"]` | `["c","d"]` | `["c","d"]` |
| `{"a":"b"}` | `["c","d"]` | `["c","d"]` |
| `{"a":"b"}` | `null` | `null` |
| `{"a":"b"}` | `"bar"` | `"bar"` |
| `{"e":null}` | `{"a":1}` | `{"e":null,"a":1}` |

More examples:

- `Apply({"a":1,"b":2}, {"b":9,"c":3})` is `{"a":1,"b":9,"c":3}`.
- `Apply({"a":1,"b":2,"c":3}, {"b":null,"d":4,"a":9})` is
  `{"a":9,"c":3,"d":4}`.
- `Apply({"a":{"b":1,"c":2}}, {"a":{"c":null}})` is `{"a":{"b":1}}`, and
  `Apply({"a":{"b":1}}, {"a":{"b":null}})` is `{"a":{}}`.
- `Apply({"a":1}, {"a":{"b":2}})` is `{"a":{"b":2}}` and
  `Apply({"a":{"b":2}}, {"a":[1]})` is `{"a":[1]}`.
- `Apply([1,2], {"a":1})` is `{"a":1}` and `Apply(5, {"a":1})` is `{"a":1}`.

## Diff: a minimal patch

`Diff(a, b)` returns a patch whose `Apply` on `a` is `b`. A merge patch cannot
write a null member, because a null in a patch deletes the member; the rules
for a null member of `b` say what to write instead.

Two values are the same when they have the same JSON value: object members
compare as a set, whatever their order and the whitespace between them, array
elements compare one by one in their order, and a string, number, boolean or
null compares by the bytes it is written with, so `1.0` is not `1`,
`"x"` is not `"\u0078"` and `"\u0041"` is not `"A"`.

The patch holds, for every member in the order of `b`:

- a member of `b` that `a` does not have: `"key":value`, and nothing at all
  when that value is null, because a null there would delete a member that
  does not exist;
- a member that both documents have with the same value: nothing;
- a member that both have with different values: `"key":value`, except when
  both values are objects, which are diffed with these same rules instead, and
  the entry is left out when that nested diff is empty, so
  `Diff({"a":{"b":1}}, {"a":{"b":1}})` is `{}` and
  `Diff({"a":{"b":1}}, {"a":{}})` is `{"a":{"b":null}}`;
- a member that both have and whose value in `b` is null: `"key":null`, which
  deletes it.

Every member of `a` that `b` does not have is then written as `"key":null` at
the end of the patch, after the members above, in the order of `a`.

A patch that is not an object is returned for a `b` that is not an object, and
a `a` that is not an object counts as `{}`, so `Diff({"a":1}, [1,2])` is
`[1,2]`, `Diff([1], {"a":1})` is `{"a":1}`, `Diff([1], [1])` is `[1]` and
`Diff({"a":1}, "x")` is `"x"`.

Examples:

- `Diff({"a":1}, {"a":2})` is `{"a":2}`.
- `Diff({"a":1}, {"a":1})` is `{}`.
- `Diff({"a":1,"b":2}, {"b":2})` is `{"a":null}`.
- `Diff({"a":{"b":1,"c":2}}, {"a":{"c":9},"d":3})` is
  `{"a":{"c":9,"b":null},"d":3}`.
- `Diff({"x":1,"y":2,"z":3}, {"y":9,"w":4})` is
  `{"y":9,"w":4,"x":null,"z":null}`.
- `Diff({"k":1}, {"k":null})` is `{"k":null}`, and `Diff({}, {"k":null})` is
  `{}`.
- `Diff({"a":[1,2]}, {"a":[2,1]})` is `{"a":[2,1]}` and
  `Diff({"a":{"b":1,"c":2}}, {"a":{"c":2,"b":1}})` is `{}`.

Keep the module building with `go build ./...` and add no dependencies.
