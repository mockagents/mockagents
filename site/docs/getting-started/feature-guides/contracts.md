# Gate interface and behavior changes independently

**Goal:** protect a consumer against added required parameters and silent
behavior regressions. The [contract lab](../labs/contracts.md) removes a tool
and checks saved drift evidence. This project examines stricter schemas,
relaxation and a change that has no interface diff at all.

**Time:** 20 minutes. **Track:** v0.5.0 and main with one known release
limitation. [Setup](index.md#setup-once).

## Run it

```sh
python demo/workshop/feature-guides/run.py contracts --bin ./mockagents --track main
```

Expected on main:

```text
Schema tightening: exit 1
Contracts: newly required region exit 1; relaxed exit 0; behavior mutation contract 0 / suite 1
contracts: PASS
1/1 passed
```

v0.5.0 did not detect the addition of `additionalProperties: false` in this
exercise (exit 0). The release track deliberately reports that limitation
and tests the remaining gates. Do not rely on v0.5.0 alone to detect this
tightening. Main detects it as breaking. The release's expected-limitation
check is not proof of full compatibility.

## Trace the checks

`fixtures/contract.yaml` defines `release-gate` with a tool
`review_release(build)`. `contract-suite.yaml` checks the response
"Manual approval required." No deployment occurs.

The CLI extracts a baseline to temporary JSON and tests independent candidate
files, never overwriting the original. Open `contracts()` in the runner.

| Candidate | Contract CLI | Behavior suite | Decision |
| --- | --- | --- | --- |
| Add additionalProperties:false | Main 1; release 0 (known gap) | Not run on candidate | Review as breaking |
| Add required region | 1 | Not needed | Reject consumer-breaking change |
| Remove build from required list | 0 | Not run on candidate | Compatible interface, behavior still needs tests |
| Change canned response to Approved. | 0 | 1 | Reject behavior regression |

The baseline suite passes before the behavior mutation. Contract diff
checks a structural snapshot, not matching logic or application meaning.
Expected negative CLI invocations must exit with the exact asserted status;
exit 2 indicates a malformed input, not a detected contract break.

## Failure exercise

Copy the baseline YAML, add an optional field (not required) and run
`mockagents contract diff <baseline.yaml> <candidate.yaml>`. Expect exit 0.
Now mark that field required; expect exit 1. The optional-field variant is a
manual extension; required-field and relaxed checks run automatically.
Never regenerate a baseline merely to make an unexplained break disappear.

## Acceptance and troubleshooting

In CI, require both contract and behavioral checks. Review intended baseline
updates in the same PR, including client migration evidence. If contract diff
passes while the app fails, inspect changed scenario responses or match rules.
Run `mockagents validate` first for schema errors. Use
[provider drift](../../guides/provider-drift.md) for the mock-versus-provider
comparison; it is independent of this mock-versus-mock version gate and may
require current sanitized captures. See [test suites](../../guides/test-suites.md)
for JUnit/JSON outputs and [contract reference](../../guides/contract-testing.md).
