# Changelog

All notable changes to parley. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
versions follow [Semantic Versioning](https://semver.org/). The exit codes and the output of `--json` are part of what
versions promise.

## [Unreleased]

## [1.0.0] - 2026-12-25

### Added
- Requests from a pasted curl command or a short form (`POST :8000/login user=ada age:=36 q==x X-Token:abc`): JSON, forms,
  multipart, uploads and stdin; basic and bearer logins, `.netrc`, cookies, proxies, your own CA, client certificates;
  HTTP/1.1 and HTTP/2; retries when asked; downloads that resume. `--curl` prints any request as curl.
- Responses laid out and coloured on a terminal, streamed when the server streams, and byte for byte in a pipe. `--json`
  prints the whole exchange with its timings. Exit codes 0, 1, 2 and 3 for scripts.
- `.http` files, as in JetBrains' editors and VS Code's REST Client: environments, values from earlier responses, and a
  question before anything is written to production. `parley run` and `parley test`, with JUnit XML for CI.
- The time of each phase of every request, and a sentence about what was slow or wrong. `parley why` adds the layers
  below, from plumb.
- The UI: Request, History, Saved, Why and Learn; an editor with completion and vi keys; comparing two responses; a
  command palette; themes, mouse, and `--demo` with a made-up server.
- `parley secret` for the system's keychain, `parley doctor`, `parley config`, completions for bash, zsh and fish, and a
  man page.

### Security
- Logins, cookies, tokens and values from secret variables are hidden everywhere parley prints or keeps them, and never
  follow a redirect to another host, port, or from https to http. Everything from the network is cleaned before it is
  drawn, and every parser is fuzzed.
