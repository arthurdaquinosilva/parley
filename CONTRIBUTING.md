# Contributing to parley

Thanks for helping. parley aims to send exactly what was asked, to never leak a secret, and to say only what it
measured, so changes are judged on those.

## Getting started

```sh
make demo             # build and look around, with a made-up server
make run              # build and start
make check            # gofmt + vet + tests: run before every commit
```

Go 1.26 or newer (go.mod asks for the 1.27.5 toolchain, which go fetches). The UI kit is
[tuikit](https://github.com/arthurdaquinosilva/tuikit). To change parley and tuikit together, check tuikit out next to
parley and run `go work init . ../tuikit` (go.work is not committed), and check with `GOWORK=off` before committing.

## How the code is laid out

`request` describes, `client` sends and measures, `explain` judges, `show` and `ui` draw:

- `cmd/parley`: flags and subcommands, what is printed, the crash report, and what connects the UI to this machine.
- `internal/request`: a curl command or the short form to a request, and back to curl.
- `internal/exchange`: what was sent and received, plain data.
- `internal/client`: sends a request: redirects, retries, cookies, proxies, TLS, timeouts, the time of each phase.
- `internal/session`: what the command line and the UI send through. It holds the mask, the variables, the history.
- `internal/secret`: variables, `.env`, the keychain, and `Mask`, which knows the secrets and hides them.
- `internal/httpfile`: `.http` files, environments, and values from responses. `internal/expect`: what tests expect,
  and JUnit. `internal/jsonpath`: `$.a[0].b`.
- `internal/explain`: an exchange into a sentence and findings. No UI code and no network.
- `internal/plumb`: runs plumb and reads its JSON.
- `internal/show`: bodies, headers and differences as coloured text. `internal/clean`: text from the network made safe
  to draw.
- `internal/ui`: the views, built from tuikit. `theme.go` says what each colour means. `internal/editor` is its text
  editor, from quarry.
- `internal/demo`: the made-up server behind `--demo`, the tests and the screenshots.
- `internal/history`, `internal/config`: files under `~/.local/state/parley` and `~/.config/parley`.

## Making a change

- **Secrets.** Anything that is printed, kept or logged goes through the session's `Mask`. `TestNoLeaks` in
  `cmd/parley` sends known secrets and searches every output for them; a new output goes in it.
- **Send only what was asked.** What parley adds to a request is marked `Added`, and `--sent` shows it. The tests run
  the same command through curl and compare what arrives.
- **Say only what was measured.** A timeout, a refusal and an unreachable network are never merged. A new finding comes
  with a case in `internal/explain/explain_test.go` and a page in Learn.
- **Curl's options.** One that parley does not know is an error that names it. One without effect may only be accepted
  if it changes nothing but curl's own output, and is listed in `docs/requests.md`.
- **Exit codes** are an API: 0, 1, 2 and 3 mean what the man page says, and that does not change.
- **Text from the network** goes through `internal/clean` before it is drawn, and has a size limit. A new parser gets a
  fuzz target. The exception is a body in a pipe: those bytes are the user's.
- **Every network operation** has a timeout and stops when its context ends. The UI never waits for the network. Tests
  never touch the internet.
- **UI.** Follow tuikit's DESIGN.md. Every view must fill every terminal from 70×20 to 220×60 in every theme and card
  style (`frametest`); mono must stay readable. Look at the result with `make frames` and `make screenshots`. A change
  to a shared component belongs in tuikit.
- **Flags** go in `docs/parley.1`, and the completions take them from the table in `cmd/parley/main.go`; a test checks
  both. A new key goes in the help and the palette.

## Before you open a pull request

`make check race lint` pass, the changelog says what changed for users, and the screenshots are regenerated if a view
changed.

## Releasing

1. Run `make check race lint` and `make screenshots`. In CHANGELOG.md, move what is under *Unreleased* to
   `## [X.Y.Z] - date`. Commit, push, and wait for CI to pass.
2. `git tag -a vX.Y.Z -m "parley vX.Y.Z" && git push origin vX.Y.Z`. The release workflow tests and builds that tag, and
   publishes the binaries with that changelog section as the notes. It publishes nothing if a step fails.
3. Once the release is there, `make tap` with the tag checked out: it points the Homebrew formula at the release and
   pushes it. It needs `gh`, logged in, and write access to the tap.
