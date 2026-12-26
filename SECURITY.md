# Security policy

## Supported versions

Only the latest release gets security fixes.

## Reporting a vulnerability

Please do not open a public issue. Use GitHub's private vulnerability reporting instead: on the repository, open
**Security → Report a vulnerability**. You should hear back within a week. Include steps to reproduce and the impact
you expect.

## What is in scope

parley handles credentials, and talks to servers that may be hostile:

- **Secrets.** `Authorization`, `Proxy-Authorization`, cookies, headers and fields named like a key, token or password,
  logins in URLs, and values from secret variables are hidden on screen, in `--json`, the history, errors, crash reports
  and JUnit files, until `--show-secrets` or `S` asks for them. One that shows without that is in scope. So is a value
  written to a saved file where `$NAME` was.
- **What is sent, and to whom.** parley sends the request it was given. It marks what it added (`--sent`). Logins,
  cookies and headers from variables never follow a redirect to another scheme, host or port. A request that goes
  elsewhere, or carries more, is in scope.
- **TLS** is verified unless `-k`, or `# @insecure` in a file, says otherwise for that request.
- **Text from the network is hostile.** Bugs where a response moves the cursor, changes colours, sets the terminal's
  title, reorders text, crashes parley or makes it allocate without bound are in scope. In a pipe, and in a downloaded
  file, the body is deliberately unchanged.
- **plumb** is started only when asked, and is told the scheme, host, port and path, because other users of the machine
  can read a program's arguments. If the path holds a known secret, it is left out.
- **Files parley writes** for itself (history, crash reports, the remembered view, a cookie jar) are readable only by
  you.

## What is not protected

- What you type in the editor, or as an argument on the command line, is shown as you typed it, and your shell may keep
  it. Write `$NAME`.
- A secret under an ordinary name that parley was never told is a secret: `{"note": "…"}` in a response is shown, and the
  history keeps the start of each response. `history = 0` in the settings turns it off.
- The keychain protects a value from other users, not from other programs that run as you.
- A `.http` file is as trustworthy as a script: it can name any server, and put any file you can read into a request
  (`< file`). Read one from somebody else before running it.
- parley follows a redirect to any address, private ones included, as curl does with `-L`. In `.http` files it follows
  them by default.
