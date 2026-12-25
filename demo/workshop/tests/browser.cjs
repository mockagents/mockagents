// Optional maintainer check. Uses the existing gui/ test installation.
const { createRequire } = require("node:module");
const path = require("node:path");
const assert = require("node:assert/strict");
const gui = createRequire(path.resolve(__dirname, "../../../gui/package.json"));
const { chromium } = gui("playwright");
const axe = gui("axe-core");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { createInterface } = require("node:readline");

async function exercise(base) {
  const browser = await chromium.launch({ channel: process.env.WORKSHOP_BROWSER || "chrome" });
  try {
    const page = await browser.newPage({ viewport: { width: 1366, height: 940 } });
    page.setDefaultTimeout(40000);
    const issues = [];
    page.on("pageerror", error => issues.push(error.message));
    await page.route("**/*", route => {
      if (new URL(route.request().url()).origin === base) return route.continue();
      issues.push("Unexpected network request: " + route.request().url());
      return route.abort();
    });
    async function audit(name) {
      assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), name);
      if (process.env.WORKSHOP_SHOTS) {
        await page.screenshot({ path: path.join(process.env.WORKSHOP_SHOTS, name + ".png"), fullPage: true });
      }
      await page.evaluate(axe.source);
      const violations = await page.evaluate(async () => (await axe.run(document)).violations.map(
        v => [v.id, v.nodes.map(n => n.target)]));
      if (violations.length) issues.push([name, violations]);
    }
    await page.goto(base);
    await page.locator("#workspace").waitFor();
    await audit("desktop");
    const guide = page.locator("#how-mockagents-works");
    const toggleGuide = guide.locator("summary");
    await toggleGuide.focus();
    await page.keyboard.press("Enter");
    assert(await guide.locator(".guide-steps").isVisible());
    assert.match(await guide.innerText(), /call_unrelated/);
    await audit("desktop-guide");
    await toggleGuide.click();
    const apps = page.locator(".app");
    assert.equal(await apps.count(), 3);
    for (let i = 0; i < 3; i++) {
      await apps.nth(i).click();
      for (let j = 0; j < 4; j++) {
        await page.locator(".case").nth(j).click();
        await page.getByRole("button", { name: "Fixture", exact: true }).click();
        assert.match(await page.locator("#fixture pre").innerText(), /apiVersion: mockagents/);
        await page.getByRole("button", { name: "Terminal", exact: true }).click();
        assert.match(await page.locator("#cli").innerText(), /workshop.py run/);
        await page.getByRole("button", { name: "Exercise", exact: true }).click();
        await page.locator("#run").click();
        await page.locator(".outcome").waitFor();
        const verdict = await page.locator("#status").innerText();
        console.log(verdict);
        assert.match(verdict, /Check passed/);
        await page.locator("#trace summary").last().click();
        assert(await page.locator("#trace pre").last().isVisible());
      }
    }
    assert.equal(await page.locator("#score").innerText(), "12 of 12 complete");
    await audit("completed");
    await page.locator("#inspect-server").click();
    await page.locator("#agents tr").first().waitFor();
    assert.equal(await page.locator("#agents tr").count(), 9);
    assert.equal(await page.locator("#runs tr").count(), 12);
    assert.match(await page.locator("#graph").innerText(), /incident-routing/);
    const runOutcome = name => page.locator("#runs tr").filter({ hasText: name }).locator("td").nth(2);
    assert.equal(await runOutcome("invoices / partial").innerText(), "1 of 2 completed · 1 failed");
    for (const scenario of ["clean", "mismatch", "refusal"]) {
      assert.equal(await runOutcome("invoices / " + scenario).innerText(), "2 of 2 completed · 0 failed");
    }
    assert.equal(await runOutcome("dispatch / orphan").innerText(), "200 → 400");
    assert.equal(await runOutcome("incident / retry").innerText(), "503 → 503 → 200");
    assert.match(await page.locator("#runs").innerText(), /triage → lead/);
    assert.match(await page.locator("#runs").innerText(), /Cut stream/);
    await page.locator("#log").getByText("503").first().waitFor();
    const address = await page.locator("#address").innerText();
    await page.locator("#pause").click();
    await audit("desktop-server");
    await page.locator("#filter").selectOption("incident-degraded");
    assert.equal(await page.locator("#log tr").count(), 3);
    await page.locator("#learn").click();
    await page.locator(".case").nth(2).click();
    await page.locator("#run").click();
    await page.locator(".outcome").waitFor();
    assert.match(await page.locator("#status").innerText(), /Check passed/);
    await page.locator("#server").click();
    await page.waitForFunction(() => document.querySelectorAll("#runs tr").length === 13);
    await page.locator("#pause").click();
    await page.waitForFunction(() => document.querySelectorAll("#log tr").length === 6);
    assert.equal(await page.locator("#address").innerText(), address);
    await page.setViewportSize({ width: 390, height: 844 });
    await audit("mobile-server");
    await page.locator("#learn").click();
    await page.setViewportSize({ width: 390, height: 844 });
    await audit("mobile-trace");
    await page.locator("#reset").click();
    assert.equal(await page.locator("#score").innerText(), "0 of 12 complete");
    await audit("mobile");
    await toggleGuide.click();
    await audit("mobile-guide");
    await toggleGuide.click();
    await page.locator("#next").focus();
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("#title").innerText(), "An extra zero");
    assert.deepEqual(issues, []);
    console.log("Desktop, mobile, accessibility, keyboard, reset and all 12 scenarios passed.");
  } finally {
    await browser.close();
  }
}

async function main() {
  const server = spawn(process.env.PYTHON || "python", [path.resolve(__dirname, "../workshop.py"),
    "serve", "--until-eof", "--port", "0", ...process.argv.slice(2)], { stdio: ["pipe", "pipe", "inherit"] });
  try {
    const lines = createInterface({ input: server.stdout });
    const [ready] = await Promise.race([once(lines, "line"), once(server, "exit")]);
    const url = String(ready).match(/http:\/\/127\.0\.0\.1:\d+/);
    assert(url, "Workshop did not start");
    await exercise(url[0]);
  } finally {
    server.stdin.end();
  }
}
main().catch(error => { console.error(error); process.exitCode = 1; });
