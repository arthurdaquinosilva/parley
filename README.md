# parley

A terminal HTTP client that sends requests, shows the responses, and explains them. It answers two questions: *what
did the server say? And why was it slow, wrong or silent?*

![A request and its response](docs/request.svg)

```sh
parley api.example.com/users                               # GET, over https
parley POST :8000/login user=ada age:=36 'token=$TOKEN'    # JSON to localhost, a variable for the secret
parley curl -X PUT https://api.example.com/x -d @body.json # a pasted curl command
parley why https://api.example.com/slow                    # where the time went, and what is wrong
parley test api.http --env staging --junit out.xml         # a file's tests, for CI
parley                                                     # the UI (or --ui with a request to start from)
parley --demo                                              # a made-up server: nothing is sent
```

On a terminal parley shows the status, the headers and the body, laid out and coloured, then a sentence about where
the time went. In a pipe it prints the body and nothing else, byte for byte. It exits 0 for a response below 400, 1 for
400 and above or a failed test, 2 when no response came, and 3 for a mistake in the command.

parley shares its look with [pulse](https://github.com/arthurdaquinosilva/pulse),
[harbor](https://github.com/arthurdaquinosilva/harbor) and [plumb](https://github.com/arthurdaquinosilva/plumb)
through [tuikit](https://github.com/arthurdaquinosilva/tuikit).

## Installing

With Homebrew, on macOS or Linux:

```sh
brew tap arthurdaquinosilva/tap
brew trust arthurdaquinosilva/tap     # Homebrew 7 asks before loading a third-party tap
brew install parley
```

Or download a binary from the [releases](https://github.com/arthurdaquinosilva/parley/releases) (static, for macOS and
Linux on Intel and ARM; `SHA256SUMS` lists their checksums).

From source, with Go 1.21 or newer, which downloads the toolchain parley asks for by itself:

```sh
make && sudo make install         # /usr/local/bin/parley and its man page
make install PREFIX=~/.local      # or without sudo, if ~/.local/bin is on your PATH
```

Completions: `eval "$(parley completion bash)"` in `~/.bashrc`, `parley completion zsh > "${fpath[1]}/_parley"`, or
`parley completion fish > ~/.config/fish/completions/parley.fish`. Homebrew installs them by itself.

## Requests

Paste a curl command, or write the short form: a method, a URL, and items.

| Item | Is |
|---|---|
| `name=value`, `name:=json` | a field of the JSON body: a string, or any JSON |
| `name==value` | a parameter of the URL |
| `Name:value` | a header (`Name:` alone: do not send it) |

JSON, forms, multipart, uploads from files or stdin, basic and bearer logins, `.netrc`, cookies, proxies, your own CA
and client certificates, HTTP/1.1 and HTTP/2, retries, and downloads that resume all work as in curl, with its options.
An option parley does not know is an error that names it, never ignored. `--curl` prints any request as a curl command.
All of it is in [docs/requests.md](docs/requests.md); what comes back, in [docs/responses.md](docs/responses.md).

## Saved requests and tests

Requests live in `.http` files, the format of JetBrains' editors and VS Code's REST Client, so they can be committed,
reviewed, and opened by colleagues without parley. Expectations are comments, so other tools still read the file.

```http
# @name login
# @expect status 200
POST {{host}}/login
Content-Type: application/json

{"user": "ada", "password": "{{password}}"}

###
# @name me
# @expect json $.name == "Ada Lovelace"
# @expect time < 500ms
GET {{host}}/users/me
Authorization: Bearer {{login.response.body.$.token}}
```

`parley run api.http me` logs in first, because `me` needs the token. `parley test api.http` runs everything and checks
it. Environments with their variables are in `http-client.env.json`; one marked as production asks before anything that
writes. See [docs/files.md](docs/files.md).

![A file's tests](docs/saved.svg)

## The UI

- **Request** (`1`): the editor, with completion (`tab`), and the response: status, time per phase, body, headers, what
  was sent, the certificate. `ctrl+r` sends; nothing is sent while you type or paste.
- **History** (`2`): past requests. Send one again (`r`), edit it (`e`), compare two responses (`space`, then `d`).
- **Saved** (`3`): the `.http` files below this folder. Run a request (`r`), test a file (`t`), choose the environment
  (`v`).
- **Why** (`4`): where the time of this request went and what is worth knowing about it; `p` asks plumb about the way to
  the server.
- **Learn** (`5`): methods, statuses, caching, cookies, CORS, authentication, TLS and more. `w` opens the page about
  whatever is on screen.

![Two responses compared](docs/compare.svg)

`ctrl+p` finds any command by name, `y` copies (as curl, the body, the headers, the diagnosis), and `?` lists every key.

![Why it was slow](docs/slow.svg)

## Why

Every request is measured: finding the name, connecting, TLS, sending, waiting, downloading, for each redirect. parley
says only what it measured: a timeout, a refusal and an unreachable network are different answers.

```
$ parley why --demo expired.example
No response: the certificate of expired.example expired on 2026-12-01.
```

With [plumb](https://github.com/arthurdaquinosilva/plumb) installed, `parley why` also shows the layers below: this
machine, DNS, the path, TCP and TLS. plumb makes measurements of its own, so they are about the way to the server and
not about the request that was sent. It is told the scheme, host, port and path, never the query, a login or headers.

## Secrets

Write `$NAME`, and parley looks in the environment, in an ignored `.env`, and in the system's keychain, where
`parley secret set NAME` puts a value. The name is what is saved, kept in the history and copied; never the value.

Logins, cookies, tokens, API keys and whatever came from a secret variable are shown as `••••••` on screen, in
`--json`, in the history, in errors and in JUnit files. `--show-secrets`, or `S` in the UI, shows them. Two things are
not hidden: the body in a pipe or a downloaded file, which is yours unchanged, and what you type in the editor yourself.

parley sends what you ask for and nothing else: no telemetry, no update check. `--sent` shows what it added itself.
Logins never follow a redirect to another host or port, or from https to http.

## Settings

`parley config --init` writes `~/.config/parley/config.toml` with every setting explained: theme, cards, mouse, vi keys
in the editor, startup view, environment, how much history to keep (or none). `parley doctor` says what parley finds on
this machine, and sends nothing.

## Developing

```sh
make check          # gofmt, vet for macOS and Linux, tests: every screen at every size in every theme
make race           # tests with the race detector
make fuzz           # fuzz every parser, and the UI
make lint           # staticcheck and the man page
make frames         # print every screen as text, from the demo
make screenshots    # regenerate docs/*.svg from the demo
make dist           # static binaries for Linux and macOS, amd64 and arm64, and SHA256SUMS
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for how the code is laid out, and [SECURITY.md](SECURITY.md) for what parley
treats as hostile.

Not planned: load testing, gRPC, WebSocket, HTTP/3, scripts in requests, a cloud or an account.
