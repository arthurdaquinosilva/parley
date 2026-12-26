# parley

A terminal HTTP client that sends requests, shows the responses, and explains them. To parley is to talk with the
other side. It answers two questions:

> What did the server say? And why was it slow, wrong or silent?

Sibling of pulse (../pulse, system monitor), harbor (../harbor, Docker), grove (../grove, git), quarry (../quarry,
databases) and plumb (../plumb, the path to an address), built on tuikit (../tuikit). It must look and behave like
them: follow tuikit's DESIGN.md, and put shared UI changes in tuikit, not here.

## Who it is for

The user is a software engineer who will use parley every day at work, by hand and in tests and CI. They are studying
networking, so parley teaches as its siblings do. They must be able to maintain it without Claude: plain code, few
dependencies, steps written down, small commits.

## Goal

**One complete, production-grade tool, not a series of partial versions** (the user, 2026-12-25). Everything under
*What it does* belongs to 1.0. Nothing is released before all of it works, is tested and is documented. PLAN.md has
the build order and what is done: it is an order of work, not of releases. No stubs, no "later" in the code or docs.

## What it does

**Command line** (`parley GET api.dev/users`), for scripts as much as for people:

- Accepts a pasted `curl` command, or the short form: `POST :8000/login user=ada age:=36 q==x X-Token:abc`.
- On a terminal: status, headers, highlighted body. Piped: the bare body, unchanged, byte for byte. Messages go to
  stderr. `--json` prints the whole exchange, with its timings, for programs.
- Exit codes: 0 a response below 400; 1 a response of 400 or more, or a failed expectation; 2 no response; 3 a mistake
  in the command. They are an API: documented, tested, and not changed after 1.0.
- Requests: JSON, forms, multipart, bodies and uploads from files or stdin; basic and bearer login, `.netrc`; cookies;
  proxies; own CA, client certificates; HTTP/1.1 and HTTP/2; retries only when asked; download to a file, with resume.
- Responses: streamed, including server-sent events; bodies of any size without holding them in memory; binary ones
  described, not printed.
- Copy any request out as curl.

**Saved requests, environments and tests**, in `.http` files (the format of JetBrains and VS Code's REST Client), so
they can be committed, reviewed and opened by colleagues without parley:

- Several environments (dev, staging, production) with their variables. An environment marked as production asks
  before any method that writes.
- A value from one response can be used in the next request (log in, then use the token).
- `parley test FILE...`: expectations on status, headers, JSON values and time; readable output, JUnit XML for CI.
  Expectations are written as comments, so other tools still read the files.

**UI** (`parley` alone, or with a request to start from):

| View | What it shows |
|---|---|
| Request | an editor with completion, and the response as cards: status, headers, body, time per phase |
| History | past requests: search, resend, compare two responses |
| Saved | the project's requests and environments; run one, or a file's tests |
| Why | the diagnosis: this request's phases, then the layers below, from plumb |
| Learn | methods, statuses, caching, cookies, CORS, authentication, TLS, HTTP versions |

Palette, help, mouse, themes, card styles, `y` to copy, as in the siblings. `--demo` uses a made-up server.
Also: `parley doctor`, `parley config`, `parley completion`, a man page.

Not planned: load testing, gRPC, WebSocket, HTTP/3, scripting in requests, a hidden cloud or account of any kind.

## Diagnosis

1. **The real request**, always measured: DNS, connect, TLS, wait, download, each redirect, the certificate; then a
   sentence saying where the time went or what failed.
2. **The layers below**: `plumb why --json URL`, run only when the user asks. plumb makes measurements of its own, so
   say so: it does not explain the exact request sent. Not installed: say how to get it. Without its answer, all else
   works.
   - Its packages are `internal`, so the JSON is the boundary. Do not copy its probes here. Test against saved output.
   - Pass scheme, host, port and path only: never the query, a login or headers, which may be secret, and which other
     users of the machine could read in the process list.

## Rules

- **Never leak a secret.** `Authorization`, cookies, `Proxy-Authorization`, API-key headers, logins in URLs, and
  values that came from a secret variable are masked on screen, in history, `--json`, logs, errors, crash reports and
  JUnit files. Seeing one takes an explicit key or flag. A test sends known secrets and searches every output for them.
- Saved files keep `$NAME`, never its value. Secrets come from the environment, an ignored `.env`, or the system
  keychain. No keychain: say so and what to use instead, never fall back to plain text silently.
- History files are readable by the user only (0600), limited in size, and can be turned off.
- **Send exactly what was asked, and only that.** Nothing is sent while typing. No telemetry, no update check. Show
  what parley added itself (User-Agent, Content-Type).
- **Say only what was measured.** A timeout, a refusal and an unreachable network are different answers.
- TLS is verified unless `-k` is given, each time; the UI then keeps saying that it is not verified.
- Credentials never follow a redirect to another host, port, or from https to http.
- An unknown or unsupported curl option is an error that names it, never ignored. Only options that change nothing but
  curl's own output may be accepted without effect, and they are listed in the docs.
- Everything from the network is hostile: clean it before it is drawn, limit what is drawn, and fuzz every parser.
  (Piped output is the exception: the bytes are the user's.) See plumb's `internal/clean`.
- Everything on the network has a timeout and can be cancelled. The UI never waits for the network.

### Traps in Go's net/http

- `Transport` asks for gzip by itself, decompresses, and removes `Content-Length`: set `DisableCompression` and decode
  here, so that what is shown is what was received.
- It may resend an idempotent request on a reused connection that died. Do not call that one attempt.
- On a redirect to another domain it drops `Authorization` and `Cookie`, but not headers such as `X-Api-Key`, and it
  does not look at the port. Handle redirects here.
- `ProxyFromEnvironment` never uses a proxy for localhost.
- A custom `TLSClientConfig` or dialer turns HTTP/2 off unless it is asked for.

## What to reuse

- **../http-term** (`:http`, Python, the user's earlier client): its syntax and tests (`tests/test_request.py`,
  `test_items.py`, `test_aliases.py`) are the starting specification: port their cases first. Port ideas, not code.
  Do not change it; it stays in use until parley replaces it. Known differences: it accepts some options
  silently, has no multipart or uploads, and its aliases become saved requests.
- **../quarry**: `internal/editor` (a text editor with vi keys; its highlighting is for SQL), `internal/secret`
  (keychain, through go-keyring), and its production warning.
- **../plumb**: layout of the repository, Makefile, CI, release workflow, `scripts/`, `internal/clean`,
  `internal/config`, completions, crash report, `internal/ui` as the example of a tuikit app.
- Copying a small package is fine. If three apps need the same one, propose moving it to tuikit.

## Layout

The boundary that matters: `request` describes, `client` sends and measures, `explain` judges, `show` and `ui` draw.

- `cmd/parley`: flags and subcommands.
- `internal/request` (curl and short syntax to a request, and back to curl), `internal/httpfile` (`.http` files,
  variables), `internal/client`, `internal/exchange` (plain data: what was sent and received), `internal/expect`
  (tests, JUnit), `internal/explain` (no UI, no network), `internal/plumb` (runs it, reads its JSON),
  `internal/secret` (keychain and masking), `internal/history`, `internal/clean`, `internal/config`, `internal/ui`,
  `internal/editor` (from quarry), `internal/show` (bodies and differences as text), `internal/jsonpath`, `internal/demo`
  (the made-up server), and `internal/session`, which the command line and the UI send through: it holds the mask, the
  variables and the history.
- The command line and the UI use the same packages: nothing works in only one of them because of where its code is.
- Dependencies: tuikit and its charm libraries, go-keyring, and the standard library. Ask before adding another. No
  cgo. Module `github.com/arthurdaquinosilva/parley`; Go as in plumb (`go 1.26.0`, toolchain 1.27.5).

## Testing

- Unit tests never touch the internet: `httptest` servers, plus raw listeners that refuse, never answer, stop halfway,
  send broken headers, or have bad certificates.
- Compare with the real `curl`: the same command through both, against a local server that records what arrives.
- Golden files for command-line output. Fuzz targets for the syntax, `.http` files, JSON drawing and `clean`.
- Every view fills every size from 70×20 to 220×60 in every theme and card style (`frametest`); mono stays readable.
- `make check` and `make lint` before committing, `make race` for client changes; look at `make frames` and
  `make screenshots` after visual ones.

## Working here

- A new flag goes in the man page and all completions; a new key in the help and the palette.
- Commits use the no-reply address of the global git config. Creating the GitHub repository, pushing, a release and
  the Homebrew tap each need the user's yes.
- Docker is colima, shared with the user's own containers: touch only those named `parley-*`, and never prune.
- Update PLAN.md in the commit that finishes a step, and this file when a decision changes.
