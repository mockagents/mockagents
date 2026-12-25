# Add an intent to a customer support agent

A store wants to quote a return window for a specific order. Write a scenario, add a test for it and prove the rule still hands off to a human when requested. Allow 10 minutes.

[Prepare the practice files](setup.md) once. Run these commands from the repository root.

## Generate a small standalone project

```sh
./mockagents init --list-templates
./mockagents init .mockagents-lab/helpdesk --template customer-support
./mockagents validate .mockagents-lab/helpdesk/agents
./mockagents test --agents-dir .mockagents-lab/helpdesk/agents .mockagents-lab/helpdesk/tests
```

Expect six passes. Use the new `helpdesk` directory for all edits. Skip `init` if you already created this project. These checks run in process, so the main practice server can stay up.

## Write the test first

Append this item to `spec.cases` in `.mockagents-lab/helpdesk/tests/support-suite.yaml`. Align `- name` with the other cases.

```yaml
    - name: return-by-order
      steps:
        - role: user
          content: "return order ORD-123"
      assertions:
        - type: scenario_matched
          value: return-window
        - type: response_contains
          value: "ORD-123 has a 30-day return window."
```

```sh
./mockagents test --agents-dir .mockagents-lab/helpdesk/agents .mockagents-lab/helpdesk/tests
```

Expect six passes and one failure. The existing `order-status` rule sees the word `order` and offers a lookup. The test asks for a different response.

## Capture the order number

Open the generated agent YAML file under `.mockagents-lab/helpdesk/agents/`. Add the following item under `spec.behavior.scenarios`, immediately **after** `escalate` and **before** `order-status`. Keep the existing fallback last.

```yaml
      - name: return-window
        match: { content_regex: 'return order (?P<ref>ORD-[0-9]+)' }
        response:
          content: '{{ .Match.ref }} has a 30-day return window.'
```

```sh
./mockagents validate .mockagents-lab/helpdesk/agents
./mockagents test --agents-dir .mockagents-lab/helpdesk/agents .mockagents-lab/helpdesk/tests
```

Expect seven passes. The named capture `ref` supplies the order number to the response template. If the test still gets a lookup, check indentation and rule order. Validation checks the definition, while the suite checks the selected scenario.

## Challenge the priority

Change just the new case's input to `human please, return order ORD-123`. Run the suite again. It should fail because `escalate` wins. Restore the original input and confirm seven passes. Keep this project separate from other agents using `gpt-4o`.

[Scenario packs](../../guides/scenario-packs.md) · [YAML fields](../../guides/yaml-schema.md) · [Response templates](../../guides/response-templates.md) · [CI checks](testing.md)
