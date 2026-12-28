# Test in CI

There are two things to run on a pull request, and most projects want both:

1. **Your test suites**: does the mock still behave as the YAML promises? Use
   `mockagents test`. No server is needed.
2. **Your application's tests** against a running mock server.

## GitHub Actions: run test suites

The examples use the layout from `mockagents init`. Commit both `agents/` and
`tests/` at your project root. If suites live alongside the agents, omit the
separate suite path. Without one, the CLI searches the agents directory.

```yaml title=".github/workflows/mockagents.yml"
name: MockAgents
on: [push, pull_request]
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: mockagents/mockagents/deploy/actions/mockagents-test@main
        with:
          agents-dir: ./agents
          suites: ./tests
          version: v0.5.0
```

The action installs the CLI, runs `mockagents validate`, runs every `TestSuite`,
and writes a JUnit report to `mockagents-junit.xml`. The job fails if any case
fails.

| Input | Default | Meaning |
|---|---|---|
| `agents-dir` | `./agents` | Folder with your YAML |
| `suites` | *(empty)* | Suite file or folder, if suites live outside `agents-dir` |
| `version` | `latest` | CLI version. Pin a tag so runs are repeatable |
| `junit-output` | `mockagents-junit.xml` | Report path, also exposed as the `junit-report` output |
| `skip-validate` | `false` | Skip the validation step |
| `go-version` | `1.26.12` | Go toolchain used to build or install the CLI |
| `source-path` | *(empty)* | Build the CLI from a checkout instead of installing it |

Pin the action itself too. Replace `@main` with a release tag or a commit SHA.

## GitHub Actions: test your application

Use `setup-mockagents` for application tests that read provider settings from
the environment. The example assumes your `requirements.txt` includes pytest
and your application's dependencies. A test using the MockAgents pytest
fixture should [install only the binary](#if-your-tests-start-their-own-server).

```yaml title=".github/workflows/app-tests.yml"
name: App tests
on: [push, pull_request]
permissions:
  contents: read
jobs:
  test:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: mockagents/mockagents/deploy/actions/setup-mockagents@main
        with:
          agents-dir: ./agents
          version: v0.5.0
      - uses: actions/setup-python@v5
        with:
          python-version: "3.12"
      - run: pip install -r requirements.txt
      - run: pytest
```

Later steps in the job see these variables:

| Variable | Value |
|---|---|
| `MOCKAGENTS_BASE_URL` | `http://127.0.0.1:8080` |
| `OPENAI_BASE_URL` | `http://127.0.0.1:8080/v1` |
| `OPENAI_API_KEY` | `mock-key` |
| `ANTHROPIC_BASE_URL` | `http://127.0.0.1:8080` |
| `ANTHROPIC_API_KEY` | `mock-key` |

There is no Gemini, Bedrock, or Ollama variable. Build those base URLs from
`MOCKAGENTS_BASE_URL` in your test configuration.

The action waits until the server is ready and fails the job if it is not. Its
log is at `$RUNNER_TEMP/mockagents.log`. Set `start: "false"` to install the CLI
only, or `port` to change the port.

## GitLab CI

Copy the job from
[`deploy/ci/gitlab-ci.yml`](https://github.com/mockagents/mockagents/blob/main/deploy/ci/gitlab-ci.yml),
or write a small one:

```yaml title=".gitlab-ci.yml"
mockagents:
  stage: test
  image: golang:1.26.12-alpine
  script:
    - apk add --no-cache git
    - go install github.com/mockagents/mockagents/cmd/mockagents@v0.5.0
    - export PATH="$(go env GOPATH)/bin:$PATH"
    - mockagents validate ./agents
    - mockagents test --agents-dir ./agents --format junit ./tests > mockagents-junit.xml
  artifacts:
    when: always
    reports:
      junit: mockagents-junit.xml
```

GitLab shows the JUnit results on the merge request.

## Any other CI system

Install the binary, then:

```bash
mockagents validate --strict ./agents
mockagents test --agents-dir ./agents --format junit ./tests > mockagents-junit.xml
```

Open `mockagents-junit.xml` and check the case count. The basic starter has
three cases. A missing suite is a configuration error.

| Exit code | Meaning |
|---|---|
| `0` | Everything passed |
| `1` | At least one test case failed, or `validate` found errors |
| `2` | The command could not run: a missing folder, for example. For `test`, also an invalid file or no suites |

To test an application, run this Bash snippet in one CI step. Use an unused
port on an isolated runner. Replace `python -m pytest` with your test command.

```bash
set -eu
mockagents start --agents-dir ./agents > mockagents.log 2>&1 &
server_pid=$!
trap 'kill "$server_pid" 2>/dev/null || true' EXIT
ready=0
for i in {1..50}; do
  kill -0 "$server_pid" 2>/dev/null || break
  if curl -fsS --max-time 2 http://127.0.0.1:8080/api/v1/ready > /dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.2
done
if [ "$ready" != 1 ]; then
  echo "MockAgents failed to become ready. Check mockagents.log." >&2
  exit 1
fi
export OPENAI_BASE_URL=http://127.0.0.1:8080/v1 OPENAI_API_KEY=mock
python -m pytest
```

Readiness checks the loaded fixtures and, when enabled, the log store.
The liveness probe can succeed before those checks pass.

## If your tests start their own server

The [pytest plugin](../sdk/python-sdk.md) and the
[Vitest helper](../sdk/typescript-sdk.md) start and stop a server for each run, so you
only need the binary. They do not search `PATH`. Tell them where it is, before the
step that installs the Python SDK, which adds its own `mockagents` command:

```yaml
- uses: mockagents/mockagents/deploy/actions/setup-mockagents@main
  with:
    start: "false"
    version: v0.5.0
- run: echo "MOCKAGENTS_BINARY=$(which mockagents)" >> "$GITHUB_ENV"
- run: pytest
```

## Tips

- **Fail on breaking changes.** Add a [contract check](../guides/contract-testing.md)
  so that removing a tool your code relies on fails the build.
- **Check offline behavior.** Remove real keys, disable fallback providers and
  restrict outbound access during tests. Keep the local mock reachable.
- **Keep the log on failure.** If you start the server yourself, upload
  `mockagents.log` as an artifact. It names the scenario that matched each request.
  `setup-mockagents` logs only warnings and errors.
