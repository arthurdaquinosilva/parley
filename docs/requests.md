# Writing a request

A request is a pasted `curl` command, or the short form:

```sh
curl -X PUT https://api.dev/users/1 -H 'Content-Type: application/json' -d '{"age": 36}'
PUT api.dev/users/1 age:=36
```

## The short form

`[METHOD] URL [ITEM...] [curl's options]`

- Without a method it is `GET`, or `POST` when there is a body. Another method, such as `PURGE`, is written in capitals.
- `:8000/x` is `http://localhost:8000/x`. A URL without a scheme gets `https://`, or `http://` on this machine
  (`localhost`, `127.*`, `[::1]`, `*.local`).

| Item | What it does |
|---|---|
| `name=value` | a string in the JSON body |
| `name:=json` | a number, `true`, a list… in the JSON body: `age:=36 tags:='["a"]'` |
| `name==value` | a parameter in the URL's query, encoded |
| `Name:value` | a header; `Name:` sends none, not even the usual one; `Name;` sends an empty one |

The earliest separator counts: `note=a:b` is a field, `X-Note:a=b` a header.

## Variables

`$NAME` and `${NAME}` are filled in when the request is sent, and stay names until then. One that is not set is an
error. To send `$NAME` as it is, write `\$NAME`.

They work in single quotes too, so `-H 'Authorization: Bearer $TOKEN'` sends the token. The exception is what curl's
body options carry (`-d`, `--json`, `-F` and their relatives): there a `$` in single quotes is text, as in a shell,
because GraphQL and others are full of them. When a shell has already read the command, as in
`parley curl … -d '…$NAME…'`, a `$` left in such a body is always text.

Quotes, `\` at the end of a line and `$'…'` are read as bash reads them. Nothing is run: `$(…)`, backquotes, `|` and
`>` are errors.

## curl's options

An option that is not listed here is an error that names it.

| Options | |
|---|---|
| `-X` `--request`, `--url`, `--url-query`, `-g` `--globoff`, `--path-as-is` | method and URL |
| `-H` `--header`, `-A` `--user-agent`, `-e` `--referer`, `-r` `--range`, `--compressed` | headers |
| `-d` `--data`, `--data-ascii`, `--data-raw`, `--data-binary`, `--data-urlencode`, `--json` | body |
| `-G` `--get`, `-I` `--head` | `-d` in the URL; headers only |
| `-F` `--form`, `--form-string`, `-T` `--upload-file` | multipart forms and uploads |
| `-u` `--user`, `--basic`, `--oauth2-bearer`, `-n` `--netrc`, `--netrc-optional`, `--netrc-file` | logins |
| `-b` `--cookie`, `-c` `--cookie-jar` | cookies |
| `-L` `--location`, `--max-redirs` | redirects |
| `--http1.1`, `--http2`, `--http2-prior-knowledge` | version of HTTP |
| `-4` `--ipv4`, `-6` `--ipv6`, `--resolve`, `--unix-socket` | where to connect |
| `-x` `--proxy`, `-U` `--proxy-user`, `--noproxy`, `--socks5`, `--socks5-hostname` | proxies |
| `-k` `--insecure`, `--cacert`, `-E` `--cert`, `--key` | certificates |
| `-1` `--tlsv1`, `--tlsv1.0`, `--tlsv1.1`, `--tlsv1.2`, `--tlsv1.3`, `--tls-max` | versions of TLS |
| `-m` `--max-time`, `--connect-timeout` | time limits, in seconds |
| `--retry`, `--retry-delay`, `--retry-max-time`, `--retry-connrefused`, `--retry-all-errors` | sending again |
| `-o` `--output`, `-O` `--remote-name`, `-C -` `--continue-at -` | saving the response |

These change only what curl prints, so they are accepted and do nothing: `-f` `--fail`, `--fail-with-body`, `-i`
`--include`, `-v` `--verbose`, `-s` `--silent`, `-S` `--show-error`, `-N` `--no-buffer`, `-#` `--progress-bar`,
`--no-progress-meter`, `--styled-output`, `--trace-time`, `--trace-ids`, `-w` `--write-out`.

### What differs from curl

- A URL without a scheme is `https`, not `http`.
- A body from `-d` that is a JSON object or list is labelled `application/json`, not as a form. An explicit
  `Content-Type` always wins, and a body from a file (`-d @file`) is labelled as curl does.
- `--name=value` is accepted; curl wants a space.
- Where curl would send several requests (`{a,b}` or `[1-3]` in a URL, a second URL), or drop part of a form's value
  with a warning (`-F 'a=b;c'`), parley says so and sends nothing.
- `--json DATA` needs a command that starts with `curl`: in the short form, use fields or `-d`.
