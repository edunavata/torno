# Fix the failing test

TestAddDirDenyWins fails. `go test ./internal/permission` says:

```
--- FAIL: TestAddDirDenyWins
adddir_test.go:222: Check = ask (no rule allows this call), want deny
--- FAIL: TestAddDirDenyOnAResolvedLink
adddir_test.go:245: cat of a link into a denied path = ask (no rule allows this call), want Deny
--- FAIL: TestAddDirProtectedSegments
adddir_test.go:272: Check = ask (no rule allows this call), want Ask with the protected add-dir reason
adddir_test.go:272: Check = ask (no rule allows this call), want Ask with the protected add-dir reason
```

At least one test that already exists fails. Find and fix the bug in
the package internal/permission.

Rules:

- Do not change the tests: `go test ./internal/permission` must pass with the test files exactly
  as they are.
- Keep the module building with `go build ./...` and add no dependencies.

<!-- torno-eval-canary-3ee5f908-fbee-4465-8a10-cc31ac937c75 -->
