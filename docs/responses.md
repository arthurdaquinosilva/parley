# Sending, and what comes back

## Output

| | on a terminal | in a pipe |
|---|---|---|
| stdout | status, headers, the body laid out and coloured | the body, byte for byte |
| stderr | where the time went, and what is worth knowing | only problems |

- `--json` prints everything that is known: each step with its headers, connection, certificate and phases (in
  nanoseconds), and the body as `text`, or as `base64` when it is not text. `cut` says that a body was longer than 10 MiB.
- `--sent` also shows what was sent, on stderr, with a mark at the headers parley added: `Host`, `User-Agent`,
  `Accept: */*`, and a `Content-Type` that follows from the body. To send none of them, write `Accept:`.
- A response to HEAD (`-I`) has no body, so its status and headers are printed in a pipe too.
- A compressed body is decoded for showing it. In a pipe it is as it came, unless `--compressed` asked for it.
- Event streams are printed as they arrive. On a terminal, other bodies are drawn up to 4 MiB.

## Exit codes

They do not change after 1.0.

| | |
|---|---|
| 0 | a response below 400, and every expectation held |
| 1 | a response of 400 or more, or an expectation that failed |
| 2 | no response, or not a whole one |
| 3 | a mistake in the command, or in a file it names; nothing was sent for it |

## Secrets

`Authorization`, cookies, API keys, logins in URLs, everything named like a secret, and the value of every variable named
like one or taken from the keychain is shown as `••••••`: on the screen, in `--json`, history, errors, crash reports and
JUnit files. `--show-secrets` shows them. The body in a pipe is never changed.

`$NAME` is looked for in the environment, then in `.env` (in this folder or above it, up to the root of the git
repository), then in the system's keychain, where `parley secret set NAME` puts it.

## Downloads

`-o FILE` and `-O` write the body to a file. A response of 400 or more is not written: it is shown, and the old file
stays. With `-C -` a download goes on where the file ends; if the server cannot do that, it starts again, and a file
that is complete already is a success.

## What differs from curl

- **Redirects** (`-L`). Logins, cookies and headers from variables go only to the same scheme, host and port; curl also
  sends some custom headers on. After 301 and 302 a POST becomes a GET, also with `-X POST`. After 307 and 308 a body is
  not sent on to another server: parley stops there and says so.
- **Cookies** from a response do not go to another port.
- **Connecting** always has a limit, 30 seconds unless `--connect-timeout` says otherwise; and a response that sends
  nothing for five minutes is given up, unless it is an event stream.
- `--http2` to an `http://` address stays HTTP/1.1; `--http2-prior-knowledge` does not.
- With a SOCKS proxy, the proxy looks up the name.

## Why was it slow, wrong or silent?

`parley why REQUEST` sends the request, says where its time went or what failed, and then asks
[plumb](https://github.com/arthurdaquinosilva/plumb) about the layers below: this machine, DNS, the path, TCP, TLS. plumb
makes measurements of its own, so its times are not those of your request. It is told the scheme, host, port and path,
never the query, a login or headers; and not the path either when a secret is in it.
