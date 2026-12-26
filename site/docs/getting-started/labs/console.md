# Inspect the server in the web console

Use a browser to answer a support question. Which rule produced the fallback reply and how could you see it again? Allow 10 minutes after the first console build.

## Choose the right screen

The [developer workshop](../workshop.md) explains the decisions made by three applications. Its **Live server** view follows the workshop's own process. The management console is a separate Next.js application that can connect to the [practice server](setup.md) on 8180.

## Start a local console

Keep that server running. Use Node.js 24+ in another terminal at the repository root. The first dependency install needs network access. Bind the console to loopback because the default practice server has open management endpoints.

=== "Windows PowerShell"

    ```powershell
    cd gui
    npm ci
    npm run build
    $env:MOCKAGENTS_API_URL = "http://127.0.0.1:8180"
    npx --no-install next start --hostname 127.0.0.1 --port 3001
    ```

=== "macOS or Linux"

    ```sh
    cd gui
    npm ci
    npm run build
    MOCKAGENTS_API_URL=http://127.0.0.1:8180 npx --no-install next start --hostname 127.0.0.1 --port 3001
    ```

Once Next.js is ready, open `http://127.0.0.1:3001` in a browser on the same computer. Find `parcel-desk` under **Agents**. Check that its model is `parcel`. Leave the page open.

## Generate two recognizable requests

In a third terminal at the repository root run the following command.

```sh
python -i demo/workshop/labs/client.py
```

```python
print(answer(chat("track ABC")))
print(answer(chat("track PK-42")))
```

1. Open **Logs**, choose `parcel-desk` under **Agent** and select **Apply**.
2. Select the numeric request ID in the newest row. Find `tracking` in the **scenario** field of the details panel.
3. Select the previous request ID. Expect `default` for the earlier `track ABC` request. Both requests returned 200.

The first input failed the tracking-number pattern. The second matched it. Body fields are intentionally empty in this setup.

If the agent is missing, check the console's server-side `MOCKAGENTS_API_URL` and restart Next.js. If only the rows are missing, clear the filters and repeat the requests. Stop the console with Ctrl+C.

[Web console tour](../../guides/web-console.md) · [Trace via HTTP](operations.md) · [Team access](teams.md)
