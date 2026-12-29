# Project context

- Go service with hexagonal architecture.
- See README.md for the domain model.

# API documentation

Endpoints are documented in `docs/openapi.yaml`. Whenever an endpoint's parameters, request body,
or response changes (including in `server.go` or the handlers under
`internal/adapters/http/server/handler`), update `docs/openapi.yaml` to match.

# Working conventions

## Go toolchain

The `go` resolved via `PATH` may be a newer Homebrew install (e.g. `/opt/homebrew/bin/go`) than
the official Go install at `/usr/local/go/bin/go`, which matches the version pinned in `go.mod`'s
`go` directive. Go's toolchain auto-switching (`GOTOOLCHAIN=auto`) doesn't fix this - it only
switches to a *newer* toolchain when the resolved one is too old, never down to match a lower
pinned version. Tools that read Go's export data (e.g. `mockery`) can fail with confusing internal
errors when run under a too-new toolchain.

Run `go`, `mockery`, or similar Go-version-sensitive commands via `/usr/local/go/bin/go` /
`PATH="/usr/local/go/bin:$PATH" mockery ...` directly, rather than relying on whatever `go` is
first on `PATH`.

## Code organization

Within a Go file, order top-level declarations as: public (exported) methods first, then private
(unexported) methods, then standalone functions (not methods on a type) last.

This applies to files built around a type with real behavior (service, repository, handler, etc.).
It doesn't apply to `model.go`-style files, where structs and their own methods (e.g. `ToDomain()`)
are declared together.

## Comments

No multi-line comments on functions/methods. Many need no comment at all - a well-named
function doesn't need one. When a comment is warranted: one line, two at the absolute most -
never three or more. If it doesn't fit in two lines, cut it down rather than wrapping to a
third line. It must explain a non-obvious *why* or a tricky detail, never restate *what* the
code already says.

## Test files

Unit tests: one test file per implementation file (`foo.go` → `foo_test.go`), never split a
file's tests across multiple test files. Add new test functions to the existing `_test.go` file.

Unit test files use the external `package foo_test` (not the internal `package foo`), and test
only exported (public) methods/functions - never reach into unexported internals directly. This
keeps tests black-box (verifying observable behavior, not implementation) and avoids import
cycles when a shared test-fixture package (e.g. `testutils`) needs to import the package under
test for other fixtures.

Within a test file, order top-level functions the same way as the code under test: tests for
public methods first, then fake/fixture helper functions (e.g. `fakeAppScript`) last.

Functional tests (`functionaltests/`): one file per triggered endpoint/scenario, not per
implementation file - e.g. `trigger_result_check_test.go` and
`trigger_subscriber_notification_test.go` both test `trigger.go`, split by endpoint.

When unit testing a gin handler or middleware, prefer `gin.CreateTestContext` and call the
`gin.HandlerFunc` directly over spinning up a real `gin.Engine`/router. Only reach for a real
engine (`gin.New()` + `r.Use()`/`r.GET()` + `r.ServeHTTP()`) when the behavior under test genuinely
requires a real handler chain (e.g. panic recovery, goroutine-based timeout middleware).

When stubbing a mockery-generated mock's method call, prefer the real expected argument value over
`mock.Anything`. Fall back to `mock.AnythingOfType("...")` only when the real value genuinely isn't
available or stable in the test (e.g. a timestamp generated inside the call), and `mock.Anything`
only when even the type can't be pinned down.

Always chain `.Once()`, `.Twice()`, or `.Times(n)` on a mock's `.On(...).Return(...)` to pin down
exactly how many times it's expected to be called - never leave a stub's call count unbounded.

## Running tests

Unit tests:
```
make unit-tests
```

Functional tests (require Docker):
```
make functional-tests
```
