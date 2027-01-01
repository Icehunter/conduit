// Serve dist on port 1420. Mock native and network boundaries only.
const { chromium, webkit } = require("playwright");
const assert = require("node:assert/strict");
async function check(engine) {
  const b = await engine.launch();
  try {
    const p = await b.newPage({ viewport: { width: 410, height: 580 } });
    p.setDefaultTimeout(5000);
    await p.addInitScript(() => {
      window.isTauri = true;
      window.cancelled = [];
      window.__TAURI_INTERNALS__ = {
        invoke: async (cmd, args) =>
          cmd === "open_browser" ? (window.url = args.url) : { port: 43210, token: "mock" },
      };
      window.fetch = async (url, opts) => {
        const { provider, id } = JSON.parse(opts.body || "{}");
        switch (new URL(url).pathname.split("/").pop()) {
          case "gate":
            return Response.json({ usable: false });
          case "start":
            return Response.json({
              id: provider,
              authUrl: "https://example.test/" + provider,
              userCode: provider === "copilot" ? "ABCD-EFGH" : undefined,
              manualUrl: provider === "claude" ? "https://example.test/manual" : undefined,
            });
          case "status":
            return Response.json(window.result || null);
          case "cancel":
            window.cancelled.push(id);
            return Response.json({});
          default:
            throw Error(url);
        }
      };
    });
    await p.goto("http://localhost:1420");
    for (const id of ["claude", "copilot", "codex", "grok"]) {
      await p.locator('[data-method="' + id + '"]').click();
      await p.locator("[data-signin]").click();
      await p.getByText("Waiting for sign-in").waitFor();
      assert.equal(await p.evaluate(() => window.url), "https://example.test/" + id);
      assert.equal(await p.getByText("Manual sign-in code").count(), Number(id === "claude"));
      assert.equal(await p.getByText("ABCD-EFGH").count(), Number(id === "copilot"));
      if (id !== "grok") await p.keyboard.press("Escape");
    }
    assert.deepEqual(await p.evaluate(() => window.cancelled), ["claude", "copilot", "codex"]);
    await p.evaluate(() => (window.result = { ok: false, error: "Sign-in expired" }));
    await p.getByText("Sign-in expired").waitFor();
    await p.evaluate(() => (window.result = { ok: true }));
    await p.locator("[data-signin]").click();
    await p.getByText("Provider connected").waitFor();
    console.log(engine.name(), "passed");
  } finally {
    await b.close();
  }
}
Promise.all([check(chromium), check(webkit)]).catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
