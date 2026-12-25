# Saved requests, environments and tests

Requests are saved in `.http` files, the format of JetBrains' editors and VS Code's REST Client. They can be committed,
reviewed, and opened by colleagues without parley: what only parley knows is written as comments.

```http
@base = https://{{host}}/v1

### Log in
# @name login
# @expect status 200
# @expect json $.token exists
POST {{base}}/login
Content-Type: application/json

{"user": "ada", "password": "{{$processEnv ADA_PASSWORD}}"}

### Who am I?
# @name me
# @expect json $.name contains Ada
# @expect time < 500ms
GET {{base}}/me
Authorization: Bearer {{login.response.body.$.token}}
```

```sh
parley run --env dev api.http me        # sends login first, then me
parley test --env dev api.http          # sends all, checks what they expect
parley --save api.http:new POST api.dev/users name=Ada
```

## A request

- `###` separates requests; the text after it is a title. `# @name` gives the name that other requests and
  `parley run` use.
- The first line is `METHOD URL`, or only a URL. Lines that start with `?` or `&` go on with the query.
- Then headers, an empty line, and the body. `< file` puts a file into the body, `<@ file` fills in its variables too.
  Paths start from the `.http` file's folder.
- A line that starts with `curl` is read as a curl command.
- `Authorization: Basic user password` and `Basic user:password` are both a login.

| Comment | |
|---|---|
| `# @no-redirect` | do not follow redirects; the editors do, so in a file parley does too |
| `# @timeout 5s` | the longest it may take; a number alone is seconds |
| `# @insecure` | do not verify the certificate, like curl's `-k` |
| `# @expect …` | see *Tests* |

Scripts (`> {% … %}`, `< {% … %}`, `> file.js`) are not run, and responses are not written to files (`>> file`). parley
warns about each. `# @prompt` is an error.

## Variables

| | |
|---|---|
| `{{name}}` | from `@name = value` in the file, then from the environment chosen with `--env` |
| `{{login.response.body.$.token}}` | a value from the response of the request named `login`, which is sent first |
| `{{login.response.headers.ETag}}` | one of its headers |
| `{{$processEnv NAME}}`, `{{$dotenv NAME}}`, `{{$env.NAME}}` | what `$NAME` is on the command line: a variable of the shell, of `.env`, or from the keychain |
| `{{$uuid}}`, `{{$guid}}`, `{{$random.uuid}}` | a random UUID |
| `{{$timestamp}}`, `{{$isoTimestamp}}`, `{{$datetime iso8601}}`, `{{$datetime rfc1123}}` | now; `{{$timestamp -1 d}}` is a day ago |
| `{{$randomInt 1 10}}` | from 1 to 9 |

A path is `$.items[0].id`, `$['a b']`, `$.items[-1]` for the last, or `$.items.length()`.

## Environments

They are in `http-client.env.json`, beside the `.http` file or in a folder above it, as JetBrains has them:

```json
{
  "dev": {"host": "localhost:8000"},
  "production": {"host": "api.example.com", "$production": true}
}
```

`http-client.private.env.json` has the same form and is for secrets: add it to `.gitignore`; parley warns while git would
commit it. Its values are hidden wherever parley shows something, except those with a harmless name such as `host`,
`user` or `port`. `"$shared"` holds variables for every environment.

**Production asks.** An environment with `"$production": true`, or named `prod`, `production` or `live`, asks before each
method that may change something (all but GET, HEAD, OPTIONS and TRACE). Where nobody can answer, as in CI, nothing is
sent without `--yes`. `"$production": false` turns this off for a name that only looks like it.

## Tests

`# @expect SUBJECT [OPERATOR VALUE]`, as many as you like. Without one, a request is expected to have a status below 400.

| Subject | Examples |
|---|---|
| `status` | `status 200`, `status 2xx`, `status < 400`, `status != 404` |
| `header NAME` | `header ETag`, `header Content-Type contains json`, `header X-Left > 10`, `header Server missing` |
| `json PATH` | `json $.id == 7`, `json $.name == "Ada"`, `json $.tags contains "new"`, `json $.error missing` |
| `body` | `body contains "Welcome"`, `body matches ^OK` |
| `time` | `time < 500ms`, for the whole request with its redirects |

Operators: `==`, `!=`, `<`, `<=`, `>`, `>=`, `contains`, `matches` (a regular expression), `exists`, `missing`. After
`json … ==` the value is JSON, so text is in quotes; `1.0` equals `1`, and the order of an object's members does not
count.

`--junit report.xml` also writes the results for CI. Exit codes: 0 all passed, 1 an expectation failed, 2 some request
had no response, 3 a mistake in a file. A request that needs the response of one that failed is not sent.
