// Node 24 runs this TypeScript module directly. No SDK, server imports or npm install.
import { randomUUID } from "node:crypto";
import { request } from "node:http";
import { parseArgs } from "node:util";

const { values, positionals } = parseArgs({
  allowPositionals: true, options: { port: { type: "string", default: "8080" } },
});
const [scenario] = positionals;
const port = Number(values.port);
if (positionals.length !== 1 || !["available", "empty", "malformed", "orphan"].includes(scenario)
    || !Number.isInteger(port) || port < 1 || port > 65535) {
  throw new Error("Usage: node app.mts available|empty|malformed|orphan [--port 8080]");
}

type Call = { id: string; type: string; function: { name: string; arguments: string } };
type Reply = { choices?: { message: { content: string; tool_calls?: Call[] } }[];
               error?: { message: string } };
const events: { title: string; detail: string; data: unknown }[] = [];
const session = randomUUID();
const tools = [{ type: "function", function: {
  name: "check_stock", description: "Read a local stock count by SKU.", strict: true,
  parameters: { type: "object", additionalProperties: false, required: ["sku"],
    properties: { sku: { type: "string" } } },
} }];

async function chat(messages: unknown[]) {
  const body = { model: "workshop-stock", tools, messages };
  // Use an explicit loopback transport with no proxy or redirect handling.
  const reply = await new Promise<{ status: number; json: Reply }>((resolve, reject) => {
    const req = request({
      hostname: "127.0.0.1", port, path: "/v1/chat/completions", method: "POST",
      agent: false, signal: AbortSignal.timeout(4000),
      headers: { "Content-Type": "application/json", "X-Session-Id": session },
    }, res => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", chunk => { text += chunk; });
      res.on("error", reject);
      res.on("end", () => {
        try { resolve({ status: res.statusCode ?? 0, json: JSON.parse(text) }); }
        catch (error) { reject(error); }
      });
    });
    req.on("error", reject);
    req.end(JSON.stringify(body));
  });
  events.push({ title: messages.length === 1 ? "Request a stock check" : "Return the tool result",
    detail: "POST /v1/chat/completions · HTTP " + reply.status, data: { request: body, ...reply } });
  return reply;
}

async function run() {
  const stock = new Map([["PACK-7", 8], ["PACK-9", 0]]);
  const sku = scenario === "empty" ? "PACK-9" : "PACK-7";
  const order = { sku, units: 3 };
  const input = { role: "user", content: "Need 3 " + sku + (scenario === "malformed" ? " (damaged label)" : "") };
  const first = await chat([input]);
  const message = first.json.choices?.[0].message;
  const calls = message?.tool_calls;
  if (first.status !== 200 || calls?.length !== 1 || !calls[0].id ||
      calls[0].type !== "function" || calls[0].function.name !== "check_stock") {
    throw new Error("Expected exactly one check_stock call: " + JSON.stringify(first));
  }
  const call = calls[0];
  let args;
  try { args = JSON.parse(call.function.arguments); }
  catch {
    events.push({ title: "Block malformed arguments", detail: "JSON parsing failed before any stock lookup.",
      data: { raw: call.function.arguments, lookups: 0 } });
    return { decision: "blocked", summary: "Invalid JSON. The stock tool was never called." };
  }
  if (!args || args.sku !== order.sku || Object.keys(args).length !== 1 || !stock.has(args.sku)) {
    throw new Error("The tool request does not match the order.");
  }
  const units = stock.get(args.sku)!;
  const result = { role: "tool", tool_call_id: scenario === "orphan" ? "call_unrelated" : call.id,
    content: JSON.stringify({ sku, units }) };
  events.push({ title: "Read the local inventory", detail: sku + " · " + units + " available, 3 requested",
    data: { order, result, expected_call_id: call.id } });
  const second = await chat([input, message, result]);
  if (second.status === 400 && /call.*id|call_unrelated/i.test(second.json.error?.message ?? "")) {
    return { decision: "rejected", summary: "Strict tool validation rejected the unmatched call ID. No pick ticket." };
  }
  const answer = second.json.choices?.[0].message;
  const pick = units >= order.units;
  const expected = (pick ? "Pick " : "Backorder ") + sku + ".";
  if (second.status !== 200 || answer?.tool_calls?.length || answer?.content !== expected) {
    throw new Error("The reply disagrees with inventory: " + JSON.stringify(second));
  }
  events.push({ title: "Verify the recommendation", detail: "The reply agrees with the local stock count.",
    data: { expected, received: answer.content } });
  return { decision: pick ? "pick" : "backorder", summary: expected + " The order needs three units." };
}

console.log(JSON.stringify({ ...await run(), events }));
