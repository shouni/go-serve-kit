# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Go Serve Kit (`github.com/shouni/go-serve-kit`) is a Go library (not a service) of four independent
packages covering what an HTTP service writes on the *responding* side every time: defensive response
headers, picking a representation, declaring the process's role, and serving embedded static files.
**It does not own the server itself** — no `http.Server`, no router, no `main`. `README.md` covers the
premises and one end-to-end example; each package's godoc carries the full reasoning behind its rules.
This file lists the rules that are easy to break by editing.

**`go.mod` has no `require`**, tests included; all four packages are stdlib-only. Keep it that way — the
empty dependency set is part of what makes the kit safe to pull into anything.

**`github.com/shouni/gcp-kit` and this module do not require each other, in either direction** — do not
add an edge. Nothing here depends on GCP, so a plain HTTP service must be able to use it without a Cloud
Run kit.

## Commands

```bash
go build ./...
go vet ./...
gofmt -l .                       # must print nothing (CI fails otherwise)
go test -shuffle=on -race ./...  # what CI runs
go test ./respond -run TestWantsJSON -v        # single test
golangci-lint run ./...          # config: .golangci.yml
go run golang.org/x/exp/cmd/gorelease@latest   # run before tagging: incompatibilities + next version
```

CI (`.github/workflows/ci.yml`) is a thin caller of the shared
`shouni/workflows/.github/workflows/go-ci.yml@v1`, which runs build, vet, the `gofmt -l` check,
`go test -shuffle=on -race`, golangci-lint (at the version pinned in that workflow) and govulncheck.
**Its `fuzz-targets` list is deliberately empty**: no package here parses attacker-supplied input on its
own — `Accept` matching is a substring check, CSP and `Role` assemble configured values, and path
resolution is left to `net/http`. Add a target only if that stops being true.

## Package boundaries and why they're separate

Each package is imported on its own; nothing here imports anything else here.

- **`respond`** — writing the body (`JSON` / `Error` / `ErrorJSON` / `ServerError` / `ServerErrorJSON`)
  *and* choosing the representation (`WantsJSON`). The two live together on purpose: sharing only one of
  them lets the other drift per app (the `Content-Type` form and the handling of an encode failure).
- **`secureheaders`** — CSP, HSTS, `nosniff`, `Referrer-Policy`, `Permissions-Policy` on every response.
- **`serverrole`** — the `web` / `worker` / `both` vocabulary and `Parse`, nothing else.
- **`staticfiles`** — serving an embedded FS with `Cache-Control` decided by path.

## Invariants worth preserving

### `respond`

- **`WantsJSON` takes the `ResponseWriter` and sets `Vary: Accept` as it decides.** Deciding without
  declaring is the bug this shape prevents: with a shared cache or CDN in front, the same URL can hand
  HTML to a client that asked for JSON. Requiring `w` makes "forgot the declaration" structurally
  unwritable. (`AddVaryAccept` exists for routes that branch elsewhere and only need the declaration.)
- **The check is a substring match on `application/json`; q-values are not parsed.** So `*/*` — curl's
  default — falls to HTML, and `application/json;q=0` counts as JSON. That is acceptable because every
  consumer sends an explicit `Accept`. Do not grow a negotiation parser without that changing first.
- **`Error` vs `ErrorJSON` is chosen by the route's nature, not by taste.** A route shared by a screen and
  an API uses `Error`; a JSON-only route uses `ErrorJSON`, so callers do not have to read the body one way
  on success and another on failure.
- **5xx goes through `ServerError` / `ServerErrorJSON`, which log the cause and answer with
  `http.StatusText`.** The public-docs URL convention (§2.6) says a 5xx body carries no detail; without
  the helper each handler writes "slog then canned text" by hand, the canned text drifts, and
  `err.Error()` (connection targets, storage paths) leaks into bodies. It logs on the request context so
  `slogctx` attributes (job_id) ride along. Do not use it for 4xx; a 4xx body is the explanation the
  caller is owed, not something to hide.
- **`JSON` marshals into a buffer before writing.** Streaming a value that can fail mid-encode (`chan`,
  a cycle, a failing `MarshalJSON`) delivers truncated JSON under a 200 that is already committed. On
  failure it answers 500 with `{"error": ...}`.
- **`JSON` writes no body for 1xx / 204 / 304.** `net/http` rejects a `Write` on those statuses, so
  without the guard every `respond.JSON(w, r, 204, nil)` would log a spurious write failure that buries
  the real ones. The payload is discarded, mirroring `bodyAllowedForStatus`.

### `secureheaders`

- **The default allows no external origin and no inline style.** The premise is that third-party JS/CSS is
  self-hosted rather than pulled from a CDN; callers open only what they need via `ImageSources` /
  `MediaSources` / `ScriptSources` / `StyleSources` / `ConnectSources`.
- **Do not put a CDN in `script-src`.** Hosts like jsDelivr serve all of npm, so allowing one is
  effectively allowing any npm package (and the known CSP-bypass gadgets in them).
- **`AllowInlineStyle` exists; a `script-src` counterpart does not, and must not be added.** Allowing
  inline script removes most of what CSP is for. Keeping inline style opt-in also means the config shows
  which app needs it (Bootstrap's collapse/tab).
- **`*Sources` reject CSP keywords (`'...'`) and any-origin values (`*`, `https:`, `https://*`).**
  Without that check the missing knob above would be bypassable by `ScriptSources: {"'unsafe-inline'"}`.
  An element is exactly one source expression: whitespace, `;` and `,` inside one are rejected too,
  because values are concatenated as-is — `"https://cdn.example 'unsafe-inline'"` smuggles a second,
  unchecked expression, and `"x; object-src *"` opens a directive that has no knob at all (the first
  occurrence of a directive wins).
  `New` returns the error; `Middleware` panics on it, because config is fixed at startup and failing
  there beats serving a loosened CSP. `ContentSecurityPolicy` is deliberately not validated.
- **`object-src` / `base-uri` / `frame-ancestors` / `form-action` have no knobs.** There is no reason to
  loosen them, and a silently loosened one costs more than the missing option.
- **Taking a whole CSP string (`ContentSecurityPolicy`) is the escape hatch, not the interface.** Passing
  it moves responsibility for `object-src 'none'`, `base-uri`, and the rest to the caller, where they
  quietly fall out.
- HSTS defaults to one year and never sets `preload` (withdrawal requires a request to browser vendors);
  a negative max-age omits the header.

### `serverrole`

- **Unset and unknown values are both errors — never fold unset into `both`.** Folding unset means one
  missing environment variable brings worker routes back onto the public web surface; silently accepting
  an unknown value deploys a service that serves no routes at all. Both should fail at startup.
- **`Role` implements `encoding.TextUnmarshaler`** so decoders run `Parse` at bind time. Without it, a
  decoder only sees a defined string type, assigns an unknown value, and a forgotten `Parse` leaves both
  `ServesWeb` and `ServesWorker` false. Rejecting *unset* is the tag's job (`env:"SERVER_ROLE,required"`).
- **The kit never branches on the role.** What each surface serves is the consuming router's decision, so
  an app needing a fourth role declares its own constant and wraps `Parse` without touching this package.

### `staticfiles`

- **Own files get 5 minutes, `vendor/` gets a year of `immutable`.** A `//go:embed` FileServer emits
  no `Last-Modified`, so revalidation depends on the kit's `ETag`; versioned vendor paths are split
  out to avoid even that round trip.
- **`ETag` is computed once in `New` from file contents** (SHA-256 truncated to 128 bits, strong
  validator), and `http.FileServer` turns a matching `If-None-Match` into a 304. This assumes the FS is
  immutable after startup, which is true of `embed.FS`; `DisableETag` exists for `os.DirFS` in
  development, where a stale tag would 304 old content.
- **404s carry no `Cache-Control`.** A year of `immutable` on a missing vendor path would hide a file
  added later for that entire year.
- **Directories 404 instead of listing.** `http.FileServer` would otherwise serve an index of `/static/`.
  `index.html` 404s for the same reason: `FileServer` 301s it to the directory.
- **`New` checks that `Dir` exists.** `fs.Sub` does not error on a missing directory, so a renamed embed
  target would surface as universal 404s at runtime instead of a startup failure.

## Testing notes

- **No assertion library, and `go.mod` must stay empty** — a test-only requirement still lands in every
  consumer's `go.sum`. Plain `testing` only.
- Test packages are **external** (`respond_test`, `secureheaders_test`, `staticfiles_test`) — black-box.
  `serverrole` is the exception and tests in-package; prefer exporting something properly over moving
  another package in.
- Doc comments state the rule and its reason in the kit's own terms; provenance (which app needed it,
  what broke before) stays out of godoc, and since the kit is consumed outside GCP, comments must not
  reason in Cloud Run / GCS terms.
- Error text is English. `staticfiles` and `secureheaders` use a `package:` prefix; `serverrole.Parse`
  starts with `server role (...)` instead. New sentinels should follow the `package: detail` form.
- Each package has an `example_test.go` with `Output:`-checked `Example` functions. The README keeps only
  the first end-to-end example (the public-docs library README convention); branch cases (`Error` vs
  `ErrorJSON`, `UnmarshalText` binding, rejected `*Sources`, `DisableETag`) belong in the Examples, so add one there
  before trimming anything from the README.

## Conventions

- **Comments, doc comments, error / log / panic messages, test assertion messages and `t.Run` / table
  `name` subtest names are English**; do not mix Japanese back in. Go style: error strings are lowercase
  with no trailing punctuation (ST1005). Japanese stays only where it is data: test fixtures passed
  through as message bodies.
- **`README.md` is English and `README.ja.md` is its Japanese version.** Update the two together; both
  carry the language switch under the badges.
