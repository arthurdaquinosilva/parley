# Plan for 1.0

The order of work. Every step ends with its tests, its docs and `make check` passing. The only release is the last
step. CLAUDE.md says what each part must do.

- [x] 1. Repository: module, Makefile, CI, lint, licence, from plumb
- [x] 2. `request`: curl and short syntax, http-term's test cases, output as curl, fuzzing
- [x] 3. `exchange` and `client`: sending, phases, redirects, TLS, proxies, cookies, multipart, uploads, streaming
- [x] 4. `secret`: masking everywhere, `$NAME`, `.env`, keychain, and the test that searches for leaks
- [x] 5. Command line: output, pipes, `--json`, exit codes, downloads, comparison with curl
- [x] 6. `httpfile`: saved requests, environments, values from responses, the production question
- [x] 7. `expect`: `parley test`, JUnit
- [x] 8. `explain` and `plumb`: the diagnosis
- [x] 9. UI: Request, History, Saved, Why, Learn; palette, help, mouse, demo
- [x] 10. `doctor`, `config`, completions, man page, crash report
- [x] 11. README, CONTRIBUTING, SECURITY, CHANGELOG, screenshots; security review. The week of real use comes after the
  release: the user asked for the release first (2026-12-25)
- [x] 12. Release 1.0: GitHub, binaries, Homebrew tap (each with the user's yes)
