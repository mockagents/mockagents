# Web console

The console is a browser UI for a running MockAgents server. Use it to browse and
edit agents, run pipelines, follow traffic, and manage tenants and keys. It is a
separate Next.js app in the
[`gui/`](https://github.com/mockagents/mockagents/tree/main/gui) folder and talks to
the server's [management API](management-api.md).

![Overview page with server status, a first-run checklist, and SDK settings](../assets/console-overview.png)

## Start it

You need Node.js 22.12 or later, a checkout of the repository, and a running server
on port 8080.

```bash
cd gui
npm ci
npm run build
npm start
```

Open <http://localhost:3001>.

!!! warning "The console is open to your network"
    `npm start` listens on all addresses of the machine. A console for a server without login
    lets everyone who opens it read logs and change agents. To keep it to yourself, start it
    with `npx next start --hostname 127.0.0.1 --port 3001`.

For a server at another address:

```bash
MOCKAGENTS_API_URL=http://mock.internal:8080 npm start
```

The browser never talks to MockAgents directly. The console's own server makes the
calls, so only *it* needs to reach that address.

!!! note
    The console is not part of the `mockagents` binary or the Docker image.

## Sign in

A default server has no login. In [multi-tenant mode](multi-tenancy.md), choose
**sign in** and paste an API key. The key is kept in an HttpOnly cookie, and what
you can do depends on its role. Set `MOCKAGENTS_SSO_ENABLED=1` for the console to
add an SSO button; see [Multi-tenancy](multi-tenancy.md#single-sign-on).

## Pages

| Page | What you do there |
|---|---|
| **Overview** | Check that the server is up and ready; copy the SDK settings |
| **Agents** | Search the catalog; delete an agent, or open it to see scenarios, tools, chaos, streaming, and its definition, and to edit it |
| **Pipelines** | See the graph, run it with an input, change nodes and edges |
| **Logs** | Filter requests by agent, session, and time; open one for its bodies; follow live |
| **Costs** | Estimated cost by model and by agent |
| **Reports** | Export the loaded requests as JSON or a printable page |
| **Audit** | Who changed what (admin role) |
| **Editor** | Paste YAML, validate it, save it as an agent |
| **Tenants & keys** | Create tenants, keys, and quota overrides (platform role) |
| **Account** | Your role and quota; rotate or burn your own key |

## Edit an agent

1. Open **Agents**, pick an agent, and choose **Edit**.
2. Change it on the **Form** tab, or on the **YAML** tab for fields that the form
   does not show. Those fields are listed and kept as they are.
3. Choose **Review changes** to see a diff.
4. Choose **Apply**.

![Editing an agent, with the pending change shown as a diff](../assets/console-edit.png)

The change is live at once and written to the agent's file. Two things to know:

- **Comments and formatting are lost.** The file is rewritten in a standard form. If
  your YAML is under version control, edit the file and let `--watch` load it.
- If somebody else saved the agent in the meantime, the console refuses to
  overwrite it, keeps your draft, and lets you compare.

To create an agent, choose **New agent** or open **Editor**, paste YAML, and choose
**Validate** and then **Save**. Saving there replaces an existing agent of the same
name without asking.

## Run a pipeline

Open a pipeline, type an **Input**, and choose **Run pipeline**. The table shows each
node's scenario, output, and latency, and lists nodes that did not run. This uses the
live server and is logged like any other request.

**Edit** opens the graph editor: drag to connect nodes, set the topology, and save.
You can change pipelines but not create them. Add new ones as YAML and restart the
server.

## Follow requests

![Log list with a request selected](../assets/console-logs.png)

On **Logs**, switch on **Live** to see requests as they arrive. Click a row for
details, and **Show request/response bodies** for the content. Filters are part of the
URL, so you can share a filtered view with a teammate.

## Create a tenant and its first key

1. Sign in with the platform key and open **Tenants & keys**.
2. Enter a name and choose **New tenant**.
3. Create the first key through the API:

    ```bash
    curl -s http://localhost:8080/api/v1/tenants/TENANT_ID/keys \
      -H "Authorization: Bearer $PLATFORM_KEY" \
      -d '{"name":"first","role":"admin"}'
    ```

4. Open the tenant. You can now mint, rotate, and delete keys there, and set a quota
   override.

!!! warning "Known issue"
    Step 3 is a workaround. For a tenant without keys, the page says *"Your API key
    cannot list keys for this tenant"* and offers no form, even to the platform key.

A new key is shown once. Copy it before you leave the page.

## Problems

| Symptom | Fix |
|---|---|
| Liveness is red but the server runs | Check `MOCKAGENTS_API_URL`. On some systems `localhost` resolves to IPv6 first; use `http://127.0.0.1:8080` |
| `EADDRINUSE` on port 3001 | `npx next start --port 3002` |
| Sign-in does not stick | A production build sets `Secure` cookies. Serve the console over HTTPS, or open it on `localhost` |
| You get "forbidden" on a page | Your role is too low. **Account** shows it |
