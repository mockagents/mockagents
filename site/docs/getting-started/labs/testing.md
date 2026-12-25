# Turn a workshop behavior into a CI test

A passing demo can regress after a fixture edit. Run two suites, deliberately break an expectation and recover. Allow 6 minutes.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

The CLI loads definitions and runs the suites in process. No listening server is needed.

## Establish a baseline

```sh
./mockagents test --agents-dir .mockagents-lab/agents examples/research-suite.yaml demo/workshop/dispatch/fixtures/suite.yaml
```

Expect **4 passed, 0 failed**. Open `examples/research-suite.yaml`. The case checks the summary, the output of the `researcher` node and a latency ceiling. The dispatch suite targets an agent directly.

## Make a failure meaningful

Copy a suite into the scratch directory with a deliberately incorrect expected summary. Run this once from the shell.

```sh
python -c "from pathlib import Path; s=Path('examples/research-suite.yaml').read_text(encoding='utf-8'); Path('.mockagents-lab/check.yaml').write_text(s.replace('Summary:', 'Missing heading:'), encoding='utf-8')"
./mockagents test --agents-dir .mockagents-lab/agents .mockagents-lab/check.yaml
```

Expect a nonzero exit and a failure for `summarizes-research`. Look at the expected text and actual output before editing the fixture. Restore `Summary:` in `.mockagents-lab/check.yaml`. Leave the source suite unchanged.

## Publish evidence from CI

```sh
./mockagents test --format junit --agents-dir .mockagents-lab/agents .mockagents-lab/check.yaml
./mockagents test --format json --agents-dir .mockagents-lab/agents demo/workshop/dispatch/fixtures/suite.yaml
```

Expect a passing XML report for the repaired case and three passing stock cases in JSON. In CI, preserve the command's exit status and collect the report even on failure. Run preparation on a clean checkout once per job. These tests cover fixture behavior. Keep [HTTP client tests](clients.md) for serialization and transport.

[All assertion types](../../guides/test-suites.md) · [GitHub Actions and GitLab CI](../ci.md) · [Contract changes](contracts.md)
