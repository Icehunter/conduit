// Run from the repository root after make build and starting pnpm dev in apps/desktop.
// NODE_PATH=/path/to/node_modules node apps/desktop/scripts/check-workspace.cjs
// Playwright and its browser are optional developer tools. Set BROWSER=webkit for WebKit.
const assert = require("node:assert/strict");
const { execFileSync, spawn } = require("node:child_process");
const { randomUUID } = require("node:crypto");
const { once } = require("node:events");
const fs = require("node:fs");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { chromium, webkit } = require("playwright");

// DECISION_SMOKE=1 drives the actual question and plan callbacks.
const mediaSmoke = process.env.MEDIA_SMOKE === "1";
const pngData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
const pdfData = Buffer.from("%PDF-1.4\n%%EOF");
const decisions = process.env.DECISION_SMOKE === "1";
const timelineSmoke = process.env.TIMELINE_SMOKE === "1";
async function exercise(browser, connection) {
  const page = await browser.newPage({
    viewport: { width: 1460, height: 860 },
    reducedMotion: process.env.REDUCED_MOTION === "1" ? "reduce" : "no-preference",
  });
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (message) => {
    if (/two children with the same key/i.test(message.text())) errors.push(message.text());
  });
  await page.addInitScript((connection) => {
    window.isTauri = true;
    const devices = [{id:"fixture",name:"Test iPhone",runtime:"iOS",booted:false}];
    const sim = window.sim = {turns: [], media: [], shutdowns: [], created: []};
    let active;
    window.__TAURI_INTERNALS__ = {
      invoke: async (command, args) => {
        if (command === "simulator_list") return structuredClone(devices);
        if (command === "simulator_catalog") {
          return [{id:"ios", name:"iOS", models:[{id:"phone", name:"iPhone"}]}];
        }
        if (command === "simulator_create") {
          sim.created.push(args);
          devices.push({id:"created", name:args.name, runtime:"iOS", booted:false});
          return "created";
        }
        if (command === "simulator_attach") {
          const device = devices.find(d => d.id === args.id);
          if (!device || device.booted === args.boot) throw new Error("Invalid attachment");
          active = device;
          active.booted = true;
          window.inputs = [];
          return [active.id + "-session", 0];
        }
        if (command === "simulator_input_available") return true;
        if (active && args?.token === active.id + "-session") {
          if (command === "simulator_frame") {
            if (sim.corruptNext) {
              sim.corruptNext = false;
              return new Uint8Array([255,216,0]).buffer;
            }
            const screen = document.createElement("canvas");
            // idb streams portrait pixels even when the device rotates.
            screen.width = 480;
            screen.height = 960;
            const ctx = screen.getContext("2d");
            ctx.fillStyle = "white";
            ctx.fillRect(0,0,480,960);
            const frame = await new Promise(resolve => screen.toBlob(resolve, "image/jpeg"));
            return frame.arrayBuffer();
          }
          if (command === "simulator_rotate") return void sim.turns.push(args.turn);
          if (command === "simulator_screenshot") {
            sim.media.push("screenshot");
            return "/Pictures/test.png";
          }
          if (command === "simulator_record_start" || command === "simulator_record_stop") {
            sim.media.push(command === "simulator_record_start" ? "start" : "stop");
            return "/Movies/test.mp4";
          }
          if (command === "simulator_shutdown") {
            sim.shutdowns.push(active.id);
            active.booted = false;
            return;
          }
          if (command === "simulator_input") return window.inputs.push(args.input);
          if (command === "simulator_detach") return window.detached = true;
        }
        if (command === "browser_control") {
          (window.browserActions ??= []).push(args.action.kind);
          if (args.action.bounds) window.browserFrame = args.action.bounds;
          return null;
        }
        if (command === "open_connection_browser") return window.openedConnector = args.provider;
        if (command === "get_server_port") return connection;
        throw new Error("Unexpected native call " + command);
      },
    };
  }, connection);
  await page.goto("http://localhost:1420");
  const button = (name) => page.getByRole("button", { name, exact: true });
  const selectView = (name) =>
    page.getByLabel("Context views").getByRole("radio", { name, exact: true }).click();
  const draft = page.getByLabel("Message Conduit");
  if (timelineSmoke) {
    let answer = 0;
    const chats = [["Amber", 2], ["Violet", 3]];
    for (const [name, count] of chats) {
      if (answer) await button("New chat").first().click();
      for (let i = 1; i <= count; i++) {
        await draft.fill(name + " prompt " + i);
        await button("Send message").click();
        await page.getByText("Answer " + ++answer, {exact:true}).waitFor();
      }
    }
    // Switch directly between populated chats to catch stale siblings,
    // leaked markers and stale popover items.
    const rail = page.getByRole("navigation", {name:"Chat timeline"});
    const bars = page.locator('[data-slot="floating-toc-bar"]');
    const items = page.locator('[data-slot="floating-toc-item"]');
    for (let i = 0; i < 30; i++) {
      const [name, count] = chats[i % 2];
      await button(i % 2 ? "Go forward" : "Go back").click();
      await page.locator("[data-chat-turn]").filter({hasText:name + " prompt " + count}).waitFor();
      await rail.first().waitFor();
      assert.equal(await rail.count(), 1);
      assert.equal(await bars.count(), count);
      await rail.locator('[data-slot="floating-toc-bar"][data-active]').waitFor();
      if (i % 5 !== 0) continue;
      await button("Browse prompts").hover();
      await items.nth(count - 1).waitFor();
      assert.equal(await items.count(), count);
      assert.ok((await items.allTextContents()).every(text => text.includes(name)));
      await items.first().click();
      await page.locator("[data-chat-turn]").first().and(page.locator(":focus")).waitFor();
      await items.first().waitFor({state:"hidden"});
    }
    assert.deepEqual(errors, []);
    return;
  }
  if (mediaSmoke) {
    await draft.waitFor();
    await page.locator('input[type="file"]').first().setInputFiles([
      {name:"shot.png", mimeType:"image/png", buffer:Buffer.from(pngData,"base64")},
      {name:"brief.pdf", mimeType:"application/pdf", buffer:pdfData},
    ]);
    await button("Remove attachment brief.pdf").waitFor();
    await button("Send message").click();
    await page.getByText("Fixture response", {exact:true}).waitFor();
    await button("Space").click();
    const uploads = page.getByRole("region", {name:"Space", exact:true});
    await uploads.getByText("brief.pdf", {exact:true}).waitFor();
    await uploads.getByText("shot.png", {exact:true}).click();
    assert.equal(await uploads.getByRole("img", {name:"shot.png"}).getAttribute("src"), "data:image/png;base64," + pngData);
    await button("Attach to draft").click();
    await button("Remove attachment shot.png").click();
    assert.deepEqual(errors, []);
    return;
  }
  if (process.env.RUNTIME_SMOKE) {
    await draft.fill("/local hello");
    await button("Send message").click();
    const dialog = page.getByRole("dialog", {name:"Local routing"});
    await dialog.getByRole("button", {name:"Send to local-router"}).click();
    await dialog.getByText("Local fixture answer", {exact:true}).waitFor();
    await dialog.getByRole("button", {name:"Close"}).click();
    await draft.fill("Check the project");
    await button("Send message").click();
    await page.getByText("Fixture response", {exact:true}).waitFor();
    await draft.fill("/local-mode local-router");
    await button("Send message").click();
    await dialog.getByText(/Local mode on/).waitFor();
    await dialog.getByRole("button", {name:"Close"}).click();
    const localMode = button("Local · local-router · Turn off");
    await localMode.waitFor();
    await draft.fill("Private draft");
    await button("New chat").first().click();
    await localMode.waitFor({state:"hidden"});
    assert.equal(await draft.inputValue(), "");
    await button("Go back").click();
    await page.getByText("Fixture response", {exact:true}).waitFor();
    assert.equal(await draft.inputValue(), "Private draft");
    await localMode.waitFor();
    const hosted = [];
    page.on("request", req => {
      if (req.method() === "POST" && /\/(messages|queue)$/.test(new URL(req.url()).pathname)) hosted.push(req.url());
    });
    await draft.press("Enter");
    await dialog.getByRole("button", {name:"Send to local-router"}).click();
    await dialog.getByText("Local fixture answer", {exact:true}).waitFor();
    await dialog.getByRole("button", {name:"Close"}).click();
    assert.deepEqual(hosted, []);
    await localMode.click();
    await button("New workflow").click();
    for (const name of ["Coordinator", "Agent teams", "Ultracode · prefer workflows"]) {
      const control = page.getByRole("switch", {name, exact:true});
      await control.press("Space");
      await page.getByRole("switch", {name, exact:true, checked:true}).waitFor({state:"attached"});
    }
    for (const [label,option] of [["Workflow isolation","Worktree"],["Workflow effort","High"],["Workflow effort","Default"]]) {
      const picker = page.getByRole("button", {name:new RegExp(label,"i")});
      await picker.click();
      await page.getByRole("option",{name:new RegExp("^"+option+"$","i")}).click();
      await picker.getByText(new RegExp("^"+option+"$","i")).waitFor();
    }
    await page.getByLabel("Workflow prompts").fill("Return the test marker");
    await button("Send prompts and run").click();
    await button("Replay workflow").click();
    const replayResponse = page.waitForResponse(r=>r.url().endsWith("/activity/workflows") && r.status()===202);
    await button("Confirm replay").click();
    const activityURL = new URL((await replayResponse).url()).pathname.replace(/\/workflows$/, "");
    await page.getByText("1 reused",{exact:true}).waitFor();
    await selectView("Tools");
    await page.getByLabel("Filter tools and extensions").fill("LSP");
    await button("LSP").click();
    await button("Test language server").click();
    await page.getByText(/Connected to the go language server/).waitFor();
    assert.deepEqual(errors, []);
    await page.close();
    return activityURL;
  }
  if (decisions) {
    await draft.fill("Plan a greeting");
    await button("Plan mode").click();
    await button("Send message").click();
    const card = page.getByRole("region", {name:"Which greeting?"});
    await card.getByLabel("Your answer").fill("Hello");
    await card.getByRole("button", {name:"Send",exact:true}).click();
    await page.getByText("Check the greeting", {exact:true}).waitFor();
    await button("Approve with default permissions").click();
    await page.getByText("Fixture response", {exact:true}).waitFor();
    assert.deepEqual(errors, []);
    return;
  }
  await draft.waitFor();
  // Keep credentials and browser authorizations entirely inside this fixture.
  const accounts = [];
  let pending;
  const host = "https://git.example.org";
  await page.route("**/api/connections**", route => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    const body = req.postDataJSON();
    const reply = (json) => route.fulfill({
      headers: { "Access-Control-Allow-Origin": "*" },
      contentType: "application/json", body: JSON.stringify(json),
    });
    if (path.endsWith("/start")) {
      pending = body;
      return reply({id:"login", authUrl:host+"/login/device", userCode:"ABCD-1234"});
    }
    if (path.endsWith("/status")) {
      if (!pending) return reply({ok:true});
      if (pending.provider === "github") return reply(null);
      accounts.push({...pending, login:"web", id:"oauth", method:"oauth"});
      pending = undefined;
      return reply({ok:true});
    }
    if (path.endsWith("/cancel")) {
      pending = undefined;
      return reply({});
    }
    if (req.method() === "GET") return reply(accounts);
    if (body.action === "remove") {
      accounts.splice(accounts.findIndex(a => a.id === body.id),1);
    } else {
      assert.equal(body.token, "sample-key");
      accounts.push({provider:body.provider, server:body.server, login:"test", id:body.provider, method:"token"});
    }
    return reply({});
  });
  await button("Settings").click();
  await button("Connections").click();
  for (const name of ["GitHub","GitLab","Gitea"]) {
    await button("Add " + name).click();
    if (name !== "Gitea") {
      await page.getByLabel("Client ID", {exact:true}).fill("registered-id");
      await button("Continue in browser").click();
      if (name === "GitHub") {
        await page.getByText("ABCD-1234").waitFor();
        await button("Cancel").click();
      } else {
        await page.getByText("web · GitLab").waitFor();
      }
      await button("Add " + name).click();
    }
    await page.getByLabel("Server URL",{exact:true}).fill(host);
    await page.getByRole("radio",{name:"Access token"}).click();
    await page.getByLabel("Personal access token",{exact:true}).fill("sample-key");
    await button("Connect").click();
    await page.getByText("test · " + name).waitFor();
  }
  if (process.env.PANE_SHOTS) await page.screenshot({path:process.env.PANE_SHOTS+"-settings.png"});
  await button("Remove web from https://gitlab.com").click();
  await button("Remove connection").click();
  await button("Add GitLab").waitFor();
  assert.equal(accounts.length,3);
  await button("Close settings").click();
  await page.getByRole("dialog", {name:"Settings"}).waitFor({state:"hidden"});
  await draft.fill("Keep this draft");
  await button("Space").click();
  const space = page.getByRole("region", { name: "Space", exact: true });
  await space.getByLabel("Search uploads").waitFor();
  assert.equal(await draft.isVisible(), false);
  if (process.env.PANE_SHOTS) {
    await page.waitForTimeout(300);
    await page.screenshot({ path: process.env.PANE_SHOTS + "-space.png" });
  }
  const review = page.getByRole("region", { name: "Code Review", exact: true });
  const actions = [];
  await page.route("**/api/review", route => {
    if (route.request().method() !== "POST") return route.continue();
    const { provider, action, number, connectionId, token } = route.request().postDataJSON();
    assert.equal(connectionId, provider);
    assert.equal(token, undefined);
    actions.push([provider, action, number]);
    return route.fulfill({
      headers: { "Access-Control-Allow-Origin": "*" },
      json: action === "diff" ? { diff: "diff --git a/example b/example\n+review fixture" } :
        { items: [{number: 8, title: "Pane changes", author: "test", base: "main", head: "fix"}] },
    });
  });
  for (const name of ["GitHub", "GitLab", "Gitea"]) {
    await button("Code Review").click();
    await button("Set up " + name).waitFor();
    if (name === "GitHub") {
      const rain = review.locator("canvas[data-review-rain]");
      await page.waitForTimeout(300);
      const start = await rain.evaluate(canvas => {
        const { width, height } = canvas;
        const pixels = canvas.getContext("2d").getImageData(0, 0, width, height).data;
        for (let i = 0; i < pixels.length; i += 4) {
          const [r, g, b, a] = pixels.subarray(i, i + 4);
          if (a > 100 && b > g + 10 && r > g + 5) return canvas.toDataURL();
        }
        return null;
      });
      assert.ok(start, "Rain contains visible purple glyphs");
      await page.waitForTimeout(500);
      const end = await rain.evaluate(canvas => canvas.toDataURL());
      assert.equal(start === end, process.env.REDUCED_MOTION === "1", "Rain respects reduced motion");
    }
    if (process.env.PANE_SHOTS && name === "GitHub") {
      await page.screenshot({ path: process.env.PANE_SHOTS + "-review.png" });
    }
    await button("Set up " + name).click();
    await review.getByRole("button",{name:/Account|Public or project token/}).click();
    await page.getByRole("option",{name:/test · https/}).click();
    await review.getByLabel("Repository URL").fill("https://git.example.org/project/repo");
    await button("Connect").click();
    await review.getByText("#8 Pane changes").click();
    await button("Draft review in chat").click();
    await draft.waitFor();
    const text = await draft.inputValue();
    assert.ok(text.startsWith("Keep this draft") && text.includes("review fixture"));
    assert.deepEqual(actions.splice(0), [[name.toLowerCase(), "connect", undefined], [name.toLowerCase(), "diff", 8]]);
    await draft.fill("Keep this draft");
  }
  await page.unroute("**/api/review");
  await page.unroute("**/api/connections**");
  await button("Space").click();
  await space.waitFor();
  await page.keyboard.press("Escape");
  await draft.waitFor();
  assert.equal(await draft.inputValue(), "Keep this draft");
  await draft.fill("");
  assert.deepEqual(errors, []);
  if (process.env.PANES_ONLY && !decisions) return;
  const panels = ["#app-layout-sidebar", "#app-layout-aside"];
  const sizes = () => page.evaluate((ids)=>ids.map(id=>document.querySelector(id)?.offsetWidth),panels);
  const waitForSizes = async (expected) => {
    await page.waitForFunction(({ids,expected}) =>
      ids.every((id,i) => document.querySelector(id)?.offsetWidth === expected[i]),
      {ids:panels,expected});
  };
  const handles=page.locator('[data-separator][role=separator]');
  await handles.nth(1).waitFor();
  await page.getByRole("separator",{name:"Resize chat history"}).waitFor();
  await page.getByRole("separator",{name:"Resize context"}).waitFor();
  const launcher = page.getByRole("dialog", {name:"Workspace tabs"});
  const launch = async (name) => {
    await button("Open workspace tab").click();
    await launcher.getByRole("button", {name,exact:true}).click();
    await launcher.waitFor({state:"hidden"});
  };
  await button("Open workspace tab").click();
  await button("Pin Browser").click();
  await page.reload();
  await selectView("Browser");
  const address = page.getByLabel("Web address");
  await address.fill("localhost:1420");
  await address.press("Enter");
  await page.waitForFunction(()=>window.browserActions?.includes("open"));
  const bounds = await page.evaluate(() => window.browserFrame);
  const field = await address.boundingBox();
  assert.ok(bounds.y >= field.y + field.height);
  assert.equal(bounds.bottom + bounds.y + bounds.height, page.viewportSize().height);
  const docked = await sizes();
  await button("Expand workspace").click();
  await page.waitForFunction(() => window.browserFrame.width > 1200);
  await page.locator("#app-layout-sidebar").waitFor({state:"hidden"});
  assert.equal((await page.locator("#context-panel").boundingBox()).width, page.viewportSize().width);
  await page.keyboard.press("Escape");
  await button("Expand workspace").waitFor();
  await page.waitForFunction(width => window.browserFrame.width === width, bounds.width);
  await waitForSizes(docked);
  await page.locator("#app-layout-sidebar").waitFor({state:"visible"});
  // StrictMode cleans up the initial mount before the browser has opened.
  assert.ok(await page.evaluate(() => !window.browserActions.slice(window.browserActions.indexOf("open")).includes("close")));
  await launch("Terminal");
  await button("Start shell").waitFor();
  await page.waitForFunction(()=>window.browserActions.at(-1)==="hide");
  await launch("iOS Simulator");
  await button("Boot and attach").waitFor();
  if(process.env.TABS_SCREENSHOT) await page.screenshot({path:process.env.TABS_SCREENSHOT});
  await button("Boot and attach").click();
  const display = page.getByRole("img",{name:"Live iOS simulator screen"});
  await display.click();
  await page.waitForFunction(() => window.inputs.length === 1);
  const screen = await display.boundingBox();
  assert.ok(screen.y + screen.height <= page.viewportSize().height);
  assert.ok(Math.abs(screen.width * 2 - screen.height) < 2);
  const x = screen.x + screen.width / 2;
  await page.mouse.move(x, screen.y + screen.height * 0.8);
  await page.mouse.down();
  await page.mouse.move(x, screen.y + screen.height * 0.2, {steps: 6});
  await page.mouse.up();
  await page.waitForFunction(() => window.inputs.length === 2);
  // A bad JPEG must leave the last good frame on screen.
  await page.evaluate(() => {window.sim.corruptNext = true;});
  await page.waitForFunction(() => !window.sim.corruptNext);
  assert.ok(await display.evaluate(async canvas => {
    await new Promise(resolve => requestAnimationFrame(resolve));
    return canvas.isConnected && canvas.getContext("2d").getImageData(50,50,1,1).data[0] > 245;
  }));
  // Exercise zoom while the next JPEG is decoding.
  for (let i = 0; i < (process.env.ZOOM_STRESS === "1" ? 50 : 3); i++) {
    await button("Zoom in").click();
    await page.waitForFunction(() => document.querySelector('canvas[aria-label="Live iOS simulator screen"]').dataset.zoom !== "fit");
    await button("Fit to panel").click();
    await page.waitForFunction(() => document.querySelector('canvas[aria-label="Live iOS simulator screen"]').dataset.zoom === "fit");
  }
  await button("Home").click();
  await page.getByLabel("Simulator text").fill("Test input");
  await button("Send text").click();
  await page.waitForFunction(() => window.inputs.length === 4);
  const [tap, swipe, home, text] = await page.evaluate(() => window.inputs);
  assert.equal(tap.kind, "tap");
  assert.equal(swipe.kind, "swipe");
  assert.ok(Math.abs(tap.aspect - 0.5) < 0.01);
  assert.ok(Math.abs(swipe.aspect - 0.5) < 0.01);
  for (const value of [tap.x, tap.y, swipe.x, swipe.endX]) assert.ok(Math.abs(value - 0.5) < 0.01);
  assert.ok(Math.abs(swipe.y - 0.8) < 0.01 && Math.abs(swipe.endY - 0.2) < 0.01);
  assert.deepEqual(home, {kind: "home"});
  assert.deepEqual(text, {kind: "text", text: "Test input"});
  for (const [name, landscape] of [["Rotate left", true], ["Rotate right", false]]) {
    await button(name).click();
    await page.waitForFunction(expected => {
      const image = document.querySelector('canvas[aria-label="Live iOS simulator screen"]');
      const box = image?.getBoundingClientRect();
      return box && box.height > 0 && Math.abs(box.width / box.height - (expected ? 2 : 0.5)) < 0.01;
    }, landscape);
  }
  assert.deepEqual(await page.evaluate(() => window.sim.turns), [1, 0]);
  await button("Take screenshot").click();
  await page.getByText("Saved /Pictures/test.png", {exact:true}).waitFor();
  await button("Start recording").click();
  await button("Stop recording").click();
  await page.getByText("Saved /Movies/test.mp4", {exact:true}).waitFor();
  await button("Start recording").click();
  await button("Stop recording").waitFor();
  await selectView("Terminal");
  await page.waitForFunction(() => window.sim.media.length >= 5);
  assert.deepEqual(await page.evaluate(() => window.sim.media), ["screenshot", "start", "stop", "start", "stop"]);
  await selectView("iOS Simulator");
  await display.waitFor();
  await button("Detach").click();
  await page.waitForFunction(() => window.detached);
  await display.waitFor({state: "hidden"});
  await button("Add simulator").click();
  await page.getByLabel("Simulator name").fill("Temporary phone");
  await button("Cancel").click();
  await button("Add simulator").click();
  await page.getByLabel("Simulator name").fill("  Smoke phone  ");
  await button("Create simulator").click();
  await button("Boot and attach").click();
  await display.waitFor();
  assert.deepEqual(await page.evaluate(() => window.sim.created), [{name:"Smoke phone",runtime:"ios",model:"phone"}]);
  await button("Shut down simulator").click();
  await page.getByRole("dialog", {name:"Shut down Smoke phone?"}).waitFor();
  await button("Cancel").click();
  await display.waitFor();
  assert.deepEqual(await page.evaluate(() => window.sim.shutdowns), []);
  await button("Shut down simulator").click();
  await button("Shut down").click();
  await button("Boot and attach").waitFor();
  assert.deepEqual(await page.evaluate(() => window.sim.shutdowns), ["created"]);
  await button("Close iOS Simulator tab").click();
  await selectView("Terminal");
  await button("Close Terminal tab").click();
  await selectView("Browser");
  assert.match(await address.inputValue(), /localhost:1420/);
  await button("Close Browser tab").click();
  await page.waitForFunction(()=>window.browserActions.at(-1)==="close");
  await button("Open workspace tab").click();
  await button("Unpin Browser").click();
  await page.keyboard.press("Escape");
  await launcher.waitFor({state:"hidden"});
  await selectView("Summary");
  const before=await sizes();
  for (const i of [0,1]) {
    const handle=handles.nth(i);
    const box=await handle.boundingBox();
    await page.mouse.move(box.x+0.5,box.y+100);
    await page.mouse.down();
    await page.mouse.move(box.x+(i?-45:45),box.y+100,{steps:8});
    await page.mouse.up();
    const dragged=await sizes();
    assert.ok(dragged[i]>before[i]+25);
    await handle.press(i?"ArrowRight":"ArrowLeft");
    const keyboard=await sizes();
    assert.ok(keyboard[i]<dragged[i]);
  }
  const saved=await sizes();
  await page.waitForFunction(([left,right])=>{
    const stored=JSON.parse(localStorage.getItem("conduit.workspace.v1") || "{}");
    return stored.left===left && stored.right===right;
  },saved);
  if(process.env.LAYOUT_SCREENSHOT) await page.screenshot({path:process.env.LAYOUT_SCREENSHOT});
  await page.reload();
  await handles.nth(1).waitFor();
  await waitForSizes(saved);
  async function togglePanes(open) {
    for (const i of [1, 0]) {
      const samples = await page.evaluateHandle(({id}) => {
        const panel = document.querySelector(id);
        const widths = [];
        const observer = new ResizeObserver(() => {
          const content = panel.querySelector("aside").getBoundingClientRect();
          widths.push({width: panel.offsetWidth, x: content.x, inner: content.width});
        });
        observer.observe(panel);
        return {widths,observer};
      }, {id: panels[i]});
      await button(i ? "Toggle context" : "Toggle chat history").click();
      await page.waitForFunction(({id,target}) => document.querySelector(id).offsetWidth === target,
        {id: panels[i], target: open ? saved[i] : 0});
      const widths = await samples.evaluate(({widths,observer}) => {
        observer.disconnect();
        return widths;
      });
      await samples.dispose();
      const intermediate = widths.filter(({width}) => width > 0 && width < saved[i]);
      assert.equal(intermediate.length > 0, process.env.REDUCED_MOTION !== "1", panels[i] + JSON.stringify(widths));
      for (const {width, x, inner} of intermediate) {
        assert.ok(Math.abs(inner - saved[i]) < 2, "The pane contents should not reflow during a slide");
        const expectedX = i ? page.viewportSize().width - width : width - saved[i];
        assert.ok(Math.abs(x - expectedX) < 2, "The whole sidebar should slide " + JSON.stringify(widths));
      }
    }
  }
  await togglePanes(false);
  await page.reload();
  await draft.waitFor();
  await waitForSizes([0,0]);
  await togglePanes(true);
  await waitForSizes(saved);
  await page.setViewportSize({width:920,height:720});
  await page.locator("#app-layout-aside").waitFor({state:"detached"});
  await button("Toggle context").click();
  await page.getByRole("dialog",{name:"Context"}).waitFor();
  await button("Close context").click();
  await page.getByRole("dialog",{name:"Context"}).waitFor({state:"hidden"});
  await page.setViewportSize({width:460,height:650});
  await button("Open chat history").click();
  await page.getByRole("dialog",{name:"Chat history"}).waitFor();
  await button("Close chat history").waitFor();
  await page.locator("input[data-history-search]:focus").waitFor();
  if(process.env.MOBILE_SCREENSHOT){
    await delay(450);
    await page.screenshot({path:process.env.MOBILE_SCREENSHOT});
  }
  await page.keyboard.press("Escape");
  await page.locator("input[data-history-search]:visible").waitFor({state:"hidden"});
  await page.setViewportSize({width:1460,height:860});
  await waitForSizes(saved);

  await draft.fill("/fix preview only");
  await button("Send message").click();
  await button("Use in draft").click();
  assert.match(await draft.inputValue(), /Please fix the following issue/);
  await draft.fill("/help");
  await button("Send message").click();
  await page.getByPlaceholder("Find a command…").fill("/review");
  await page.getByText(/\/review · Review a pull request/).first().waitFor();
  await page.keyboard.press("Escape");
  await draft.fill("/council-history");
  await button("Send message").click();
  await page.getByRole("heading", {name:"Council history"}).waitFor();
  await page.keyboard.press("Escape");
  await draft.fill("Keep this draft");
  // React Aria includes a clipped select for browser form integration.
  assert.equal(await page.locator('select:not([aria-hidden="true"] select)').count(), 0);
  await page.evaluate(() => document.fonts.ready);
  assert.ok(
    await page.evaluate(() =>
      Array.from(document.fonts).some((face) => face.family.includes("Inter") && face.status === "loaded"),
    ),
  );

  // Enter immediately. A lingering command backdrop used to swallow the next click.
  await page.keyboard.press("ControlOrMeta+k");
  const command = page.getByPlaceholder("Find a command…");
  await command.fill("plan mode");
  await command.press("Enter");
  await page.locator('[aria-label="Plan mode"][aria-pressed="true"]').waitFor();
  await page.getByRole("button", { name: /View diff for hello\.txt/ }).click();
  await button("Changed files").click();
  const findChange = page.getByPlaceholder("Find a changed file…");
  await findChange.fill("hello.txt");
  await findChange.press("Enter");
  await findChange.waitFor({state:"hidden"});
  await page.getByLabel("Review note").fill("Check the greeting");
  await button("Add to draft").click();
  await page.waitForFunction(() =>
    document.querySelector('[aria-label="Message Conduit"]').value.includes("Check the greeting"),
  );
  const reviewed = await draft.inputValue();
  assert.match(reviewed, /Keep this draft/);
  assert.match(reviewed, /hello\.txt/);

  await page.getByRole("button", { name: "Terminal", exact: true }).click();
  await page.getByLabel("Terminal command").fill("git status");
  await button("Run").click();
  await page.locator("pre").filter({ hasText: "$ git status" }).waitFor();

  await button("Connect an MCP server").click();
  const serverDialog = page.getByRole("dialog",{name:"Add MCP server"});
  await serverDialog.getByRole("radio",{name:"HTTP",exact:true}).click();
  await page.keyboard.press("Escape");
  await serverDialog.waitFor({state:"hidden"});
  await selectView("Tools");
  await page.getByLabel("Filter tools and extensions").fill("Bash");
  const toggle = page.getByRole("switch", { name: "Enable tool Bash", exact: true });
  await toggle.waitFor({ state: "attached" });
  assert.equal(await toggle.isChecked(), true);
  for (const expected of [false, true]) {
    const saved = page.waitForResponse(
      (r) => r.request().method() === "POST" && r.url().endsWith("/api/tools"),
    );
    await toggle.press("Space");
    const response = await saved;
    assert.equal(response.status(), 200);
    assert.equal((await response.json()).tools.find((t) => t.name === "Bash")?.enabled, expected);
    await page.waitForFunction(
      (value) => document.querySelector('[aria-label="Enable tool Bash"]')?.checked === value,
      expected,
    );
  }

  await selectView("Files");
  const entry = (name) => page.getByRole("row", {name});
  await entry(/examples/).click();
  await entry(/nested.txt/).click();
  await page.getByText("Nested project file", {exact:true}).waitFor();
  await button("Close preview").click();
  if (process.env.FILES_SCREENSHOT) await page.screenshot({path:process.env.FILES_SCREENSHOT});
  await entry(/preview.html/).click();
  await page.getByRole("radio", { name: "Static preview", exact: true }).click();
  const frame = page.locator('iframe[title="Static HTML preview"]');
  await frame.contentFrame().getByText("Offline preview").waitFor();
  assert.equal(await frame.getAttribute("sandbox"), "");
  assert.equal(await frame.contentFrame().locator("script, img, iframe, a[href]").count(), 0);
  await button("Close preview").click();
  await entry(/hello.txt/).click();
  const preview = page.getByRole("dialog", { name: "File preview" });
  await preview.getByText("Hello from the workspace").waitFor();
  await preview.getByRole("radio", { name: "Edit" }).click();
  await preview.getByLabel("Edit file contents").fill("Edited in Conduit");
  await button("Save file").click();
  await preview.getByText("Edited in Conduit").waitFor();
  await button("Attach to draft").click();
  await button("Remove attachment hello.txt").waitFor();
  await selectView("Tools");
  await toggle.waitFor({state:"attached"});
  await button("Settings").click();
  const settings = page.getByRole("dialog", { name: "Settings" });
  await settings.waitFor();
  for(const name of ["Account","Providers","Model roles","Appearance","Keyboard shortcuts","Runtime"]) {
    await settings.getByRole("button",{name,exact:true}).click();
    await settings.getByRole("heading",{name,exact:true}).waitFor();
    if (name === "Providers") {
      await settings.getByRole("button", {name:"Add provider"}).click();
      for (const id of ["copilot", "codex", "grok"]) {
        await page.locator('[data-method="' + id + '"]').click();
        await page.locator("[data-signin]").waitFor();
        await page.locator("[data-back]").click();
      }
      await page.getByRole("button", {name:"Back to settings"}).click();
      const remove = settings.getByRole("button", {name:/^Remove .*fixture/});
      await remove.waitFor();
      if (process.env.PROVIDERS_SCREENSHOT) await page.screenshot({path:process.env.PROVIDERS_SCREENSHOT});
      await remove.click();
      await page.getByText("Remove provider?", {exact:true}).waitFor();
      await page.keyboard.press("Escape");
      await remove.waitFor();
    }
  }
  await settings.getByRole("button", {name:"Tools and MCP"}).click();
  const toolFilter = settings.getByLabel("Filter tools and extensions");
  await toolFilter.fill("Bash");
  await toolFilter.press("Escape");
  assert.equal(await toolFilter.inputValue(), "");
  await settings.getByRole("button", {name:"Add server"}).click();
  await serverDialog.waitFor();
  await page.keyboard.press("Escape");
  await serverDialog.waitFor({state:"hidden"});
  await settings.getByRole("heading", {name:"Tools", exact:true}).waitFor();
  if (process.env.TOOLS_SCREENSHOT) await page.screenshot({path:process.env.TOOLS_SCREENSHOT});
  const inside = settings.getByRole("switch", {name:"Enable tool Bash",exact:true});
  for (const expected of [false,true]) {
    await inside.press("Space");
    await page.waitForFunction((value) => {
      const switches = document.querySelectorAll('[aria-label="Enable tool Bash"]');
      return switches.length === 2 && [...switches].every(node => node.checked === value);
    }, expected);
  }
  const search = settings.getByPlaceholder("Search settings");
  await search.fill("permissions");
  await search.press("Enter");
  const hookGrid = settings.getByRole("grid", {name:"Configured hooks"});
  const hook = hookGrid.getByRole("row").filter({hasText:"PreToolUse"});
  await hook.getByText("2", {exact:true}).waitFor();
  assert.equal(await hook.count(), 1);
  assert.doesNotMatch(await hook.innerText(), /fixture-one|fixture-two|FixtureOnly/);
  if (process.env.HOOKS_SCREENSHOT) {
    await hook.scrollIntoViewIfNeeded();
    await page.screenshot({path:process.env.HOOKS_SCREENSHOT});
  }
  const modes = settings.getByLabel("Default permissions",{exact:true});
  await modes.getByRole("radio",{name:"Standard"}).waitFor();
  for (const [name,description] of [["Accept live edits","after each batch"], ["Accept edits","end of the turn"], ["Plan only","without changing files"]]) {
    if(name==="Accept live edits") await modes.getByRole("radio",{name,exact:true}).click();
    else {
      await modes.getByRole("radio",{checked:true}).press("ArrowLeft");
      await modes.getByRole("radio",{name,exact:true}).and(page.locator(":focus")).waitFor();
      await page.keyboard.press("Space");
    }
    await modes.getByRole("radio",{name,exact:true,checked:true}).waitFor();
    await settings.getByText(new RegExp(description)).waitFor();
  }
  await button("Save default permissions").click();
  await button("Save default permissions").waitFor({state:"hidden"});
  await modes.getByRole("radio",{name:"Plan only",checked:true}).waitFor();
  await modes.getByRole("radio",{name:"Standard"}).click();
  await button("Save default permissions").click();
  await button("Save default permissions").waitFor({state:"hidden"});
  await modes.getByRole("radio",{name:"Standard",checked:true}).waitFor();
  await search.fill("");
  await settings.getByRole("radio",{name:"Status",exact:true}).click();
  const styles = settings.getByRole("radiogroup", {name:"Output style"});
  await styles.getByRole("radio", {name:"Default",checked:true}).waitFor();
  await settings.getByText("Project trust", {exact:true}).waitFor();
  const runtime = settings.getByLabel("Runtime views");
  await button("Trust this project").click();
  await button("Confirm trust").click();
  await button("Remove project trust").click();
  await button("Confirm removal").click();
  await button("Trust this project").waitFor();
  await runtime.getByRole("radio",{ name:"Rules" }).click();
  const grid = settings.getByRole("grid", {name:"Tool permissions"});
  const rows = grid.getByRole("row");
  const selectPair = async () => {
    await rows.nth(1).click();
    await rows.nth(2).click();
    await settings.getByText("2 selected").waitFor();
  };
  await selectPair();
  const filter = settings.getByPlaceholder("Filter tools");
  await filter.fill("Bash");
  await settings.getByText("2 selected").waitFor({state:"hidden"});
  const visible = await rows.count() - 1;
  assert.ok(visible > 0);
  const selectAll = rows.first().getByRole("checkbox");
  await selectAll.focus();
  await selectAll.press("Space");
  await settings.getByText(visible + " selected", {exact:true}).waitFor();
  await button("Ask").click();
  await settings.getByText(new RegExp("for " + visible + " tools? across all projects")).waitFor();
  await button("Cancel").click();
  await button("Clear selection").click();
  await settings.getByText(visible + " selected", {exact:true}).waitFor({state:"hidden"});
  await filter.fill("");
  for (const action of ["Ask", "Deny", "Remove"]) {
    await selectPair();
    if (action === "Deny" && process.env.RULES_SCREENSHOT) {
      await delay(450);
      await page.screenshot({path:process.env.RULES_SCREENSHOT});
    }
    await button(action).click();
    await settings.getByText(/for 2 tools across all projects/).waitFor();
    await button(action === "Remove" ? "Confirm removal" : "Confirm rules").click();
    const expected = action === "Remove" ? "Default" : action.toLowerCase();
    for (const index of [1,2]) await rows.nth(index).getByText(expected,{exact:true}).waitFor();
  }
  await runtime.getByRole("radio",{ name:"Automation" }).click();
  const cap = settings.getByLabel("Auto-compaction trigger cap in tokens");
  await cap.fill("45678");
  await button("Save automation").click();
  await settings.getByText("Automation saved").waitFor();
  await runtime.getByRole("radio",{ name:"Status" }).click();
  await settings.getByText((45678).toLocaleString()).waitFor();
  // Settings is portalled outside the root. Both surfaces must follow the same preset.
  await settings.getByRole("button", { name: "Appearance" }).click();
  const appearance = settings.getByRole("radiogroup", { name: "Theme" });
  let lightTokens;
  for (const name of ["Light", "Dark"]) {
    await appearance.getByRole("radio", { name }).click();
    await page.waitForFunction(
      (theme) => document.documentElement.dataset.theme === theme,
      "glass-" + name.toLowerCase(),
    );
    const [modal, chat] = await settings.evaluate((dialog) =>
      [dialog, document.querySelector("main")].map((el) => {
        const style = getComputedStyle(el);
        return ["--background", "--foreground", "--accent", "--glass-blur"].map((key) =>
          style.getPropertyValue(key).trim(),
        );
      }),
    );
    assert.ok(chat.every(Boolean));
    assert.deepEqual(modal, chat);
    // Glass uses light-dark() for its translucent surfaces. Check the rendered
    // color rather than assuming the browser selected the correct branch.
    const [accent, overlay] = await settings.evaluate((dialog) => {
      const ctx = document.createElement("canvas").getContext("2d");
      const probe = document.createElement("span");
      dialog.append(probe);
      try {
        return ["--accent", "--overlay"].map((key) => {
          probe.style.color = `var(${key})`;
          ctx.clearRect(0, 0, 1, 1);
          ctx.fillStyle = getComputedStyle(probe).color;
          ctx.fillRect(0, 0, 1, 1);
          return Array.from(ctx.getImageData(0, 0, 1, 1).data);
        });
      } finally {
        probe.remove();
      }
    });
    const light = name === "Light";
    assert.ok(accent[2] > accent[0] && accent[0] > accent[1], "Expected a purple accent");
    assert.equal(overlay[3], 204, "Expected 80% overlay opacity");
    assert.equal(overlay[0] > 128, light, "Wrong overlay color scheme");
    if (name === "Light") lightTokens = chat;
    else chat.forEach((value, index) => assert.notEqual(value, lightTokens[index]));
  }
  await page.keyboard.press("Escape");
  await settings.waitFor({ state: "hidden" });
  await button("Remove attachment hello.txt").waitFor();
  assert.equal(await draft.inputValue(), reviewed);
  await button("Remove attachment hello.txt").click();
  await draft.evaluate((field) => {
    const transfer = new DataTransfer();
    transfer.items.add(new File(["an attachment"], "notes.txt", { type: "text/plain" }));
    for (const type of ["dragover", "drop"])
      field.dispatchEvent(new DragEvent(type, { bubbles: true, cancelable: true, dataTransfer: transfer }));
  });
  await button("Remove attachment notes.txt").waitFor();

  // Delay only the HTTP acknowledgement. The SSE reply arrives normally.
  await page.evaluate(() => {
    const fetch = window.fetch.bind(window);
    window.fetch = async (url, options) => {
      const result = await fetch(url, options);
      if (options.method === "POST" && String(url).endsWith("/messages")) {
        window.fetch = fetch;
        await new Promise((resolve) => (window.loseAck = resolve));
        throw new Error("lost HTTP acknowledgement");
      }
      return result;
    };
  });
  await button("Send message").click();
  await page.getByText("Fixture response", { exact: true }).waitFor();
  await page.waitForFunction(() => !!window.loseAck);
  await page.evaluate(() => window.loseAck());
  const historySearch = page.locator("input[data-history-search]:visible");
  await historySearch.press("ArrowDown");
  await page.locator("[data-history-row]:focus").waitFor();
  await page.keyboard.press("Escape");
  await page.locator("input[data-history-search]:focus").waitFor();
  await button("Nero").click();
  await page.getByRole("radio",{name:"Custom",exact:true}).click();
  await page.getByRole("textbox",{name:"Delay in minutes"}).fill("45");
  await page.getByLabel("Follow-up message").fill("Scheduled reminder");
  await button("Schedule").click();
  await page.getByRole("button", { name: /^Follow-up ·/ }).click();
  await page.getByText("Scheduled reminder", {exact:true}).waitFor();
  await button("Cancel follow-up").click();
  await button("Schedule follow-up").waitFor();
  await draft.fill("/btw What was said?");
  await button("Send message").click();
  await page.getByText("Side answer", { exact: true }).waitFor();
  await button("Close").click();
  await page.getByText("Side answer", { exact: true }).waitFor({ state: "hidden" });
  for (const command of ["/tag qa", "/rename Smoke chat"]) {
    await draft.fill(command);
    await button("Send message").click();
    await button("Save").click();
    await button("Save").waitFor({ state: "hidden" });
  }
  await page.getByText("Smoke chat", { exact: true }).first().waitFor();
  await button("Space").click();

  await space.getByLabel("Search uploads").fill("notes");
  await space.getByText("notes.txt",{exact:true}).click();
  await space.getByText("an attachment",{exact:true}).waitFor();
  await button("Close Space").click();
  await button("More").click();
  await page.getByRole("menuitem",{name:"Scheduled"}).waitFor();
  await page.keyboard.press("Escape");
  await button("Chat options for Smoke chat").click();
  await page.getByRole("menuitem",{name:"Delete chat"}).click();
  await page.getByText(/Visible (?:text )?uploads.*will be kept/).waitFor();
  await page.getByText("Also delete chat uploads").click();
  await page.getByText(/Uploaded copies in these chats will be deleted/).waitFor();
  await button("Cancel").click();
  await draft.fill("/export");
  await button("Send message").click();
  await button("Export Markdown").click();
  await page.getByLabel("Saved Markdown").waitFor();
  await button("Close").click();
  await draft.fill("Second timeline prompt");
  await button("Send message").click();
  await page.getByText("Timeline reply",{exact:true}).waitFor();
  const checkTimeline = async () => {
    const rail = page.getByRole("navigation", {name:"Chat timeline"});
    await rail.first().waitFor();
    assert.equal(await rail.count(), 1, "Only the current chat should have a timeline");
    assert.equal(await rail.locator('[data-slot="floating-toc-bar"]').count(), 2);
    await rail.locator('[data-slot="floating-toc-bar"][data-active]').waitFor();
  };
  await checkTimeline();
  await button("Browse prompts").hover();
  const prompts = page.locator('[data-slot="floating-toc-item"]');
  await prompts.nth(1).waitFor();
  assert.match(await prompts.nth(1).innerText(), /Second timeline prompt/);
  await prompts.first().click();
  await page.locator("[data-chat-turn]").first().and(page.locator(":focus")).waitFor();
  await prompts.first().waitFor({state:"hidden"});
  await draft.fill("Draft in the first chat");
  await button("New chat").first().click();
  await draft.fill("Draft in the second chat");
  await button("Go back").click();
  await page.getByText("Fixture response", { exact: true }).waitFor();
  await checkTimeline();
  assert.equal(await draft.inputValue(), "Draft in the first chat");
  await button("Go forward").click();
  assert.equal(await page.getByRole("navigation", {name:"Chat timeline"}).count(), 0);
  assert.equal(await draft.inputValue(), "Draft in the second chat");
  await button("Send message").click();
  await page.getByText("Partial reply", { exact: true }).waitFor();
  await button("Run details").getByText("Responding").waitFor();
  if (process.env.RUN_SCREENSHOT) await page.screenshot({path:process.env.RUN_SCREENSHOT});
  await button("Go back").click();
  await page.getByText("Fixture response", { exact: true }).waitFor();

  // History can fail independently of a running model. Stop must stay usable.
  await page.route("**/messages", (route) => route.abort(), { times: 1 });
  await button("Go forward").click();
  await page.getByText(/Could not load earlier messages/).waitFor();
  await page.getByText("Partial reply", { exact: true }).waitFor();
  await button("Run details").getByText("Responding").waitFor();
  await button("Stop response").waitFor();
  await draft.fill("Keep this follow-up");
  await button("Queue message").click();
  await button("Edit queued message 1").click();
  await page.getByLabel("Edit follow-up").fill("Updated follow-up");
  await page.getByRole("region", { name: "Queued messages" }).getByRole("button", { name: "Save" }).click();
  await page.getByText(/1\. Updated follow-up/).waitFor();
  await button("Stop and keep drafts").click();
  await button("Stop response").waitFor({ state: "hidden" });
  await page.getByLabel("Waiting for cancellation").waitFor({ state: "hidden" });
  await page.getByRole("region", { name: "Queued messages" }).getByRole("button", { name: "Restore" }).click();
  assert.equal(await draft.inputValue(), "Updated follow-up");
  await button("Go back").click();
  await page.getByText("Fixture response", { exact: true }).waitFor();
  await draft.fill("/rewind 1");
  await button("Send message").click();
  await button("Rewind in new chat").click();
  await button("Rewind in new chat").waitFor({ state: "hidden" });
  await button("Actions for Smoke chat").click();
  await page.getByRole("menuitem",{name:"Delete chat"}).click();
  await button("Delete chat").click();
  await button("Actions for Smoke chat").waitFor({state:"hidden"});
  await button("Space").click();
  await space.getByRole("radio",{name:"Kept"}).click();
  await space.getByText("notes.txt",{exact:true}).click();
  await button("Remove copy").click();
  await button("Remove copy").click();
  await space.getByText(/Copies you keep/).waitFor();
  await button("Close Space").click();
  await button("Recent projects").click();
  await page.getByRole("menuitem",{name:/Remove project/}).click();
  await button("Remove project").click();
  await button("Remove project").waitFor({state:"hidden"});
  assert.deepEqual(errors, []);
}

async function main() {
  const binary = process.env.CONDUIT_SMOKE_BINARY || path.resolve(
    __dirname,
    "../../..",
    process.platform === "win32" ? "conduit.exe" : "conduit",
  );
  fs.accessSync(binary, fs.constants.X_OK);
  const home = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "conduit-workspace-")));
  const cwd = path.join(home, "project");
  const file = path.join(home, "port.json");
  const token = randomUUID();
  const env = {
    PATH: process.env.PATH,
    SystemRoot: process.env.SystemRoot,
    HOME: home,
    USERPROFILE: home,
    TMPDIR: home,
    GIT_CONFIG_NOSYSTEM: "1",
    CONDUIT_CONFIG_DIR: path.join(home, ".conduit"),
    CLAUDE_CONFIG_DIR: path.join(home, ".claude"),
    CONDUIT_SIDECAR_TOKEN: token,
  };
  let mediaRequest = "";
  let calls = 0;
  const provider = http.createServer((req, res) => {
    if (mediaSmoke) req.on("data", chunk => { mediaRequest += chunk; });
    if (process.env.RUNTIME_SMOKE && req.url === "/mcp") {
      if (req.method !== "POST") {res.writeHead(405).end();return;}
      let body="";
      req.on("data",part=>body+=part);
      req.on("end",()=>{
        const {id,method}=JSON.parse(body);
        if(id==null){res.writeHead(202).end();return;}
        const result=method==="initialize"
          ? {protocolVersion:"2025-03-26",capabilities:{tools:{}},serverInfo:{name:"fixture",version:"1"}}
          : method==="tools/list" ? {tools:[{name:"local_direct",inputSchema:{type:"object"}}]}
          : {content:[{type:"text",text:"Local fixture answer"}]};
        res.writeHead(200,{"Content-Type":"application/json"});
        res.end(JSON.stringify({jsonrpc:"2.0",id,result}));
      });
      return;
    }
    if (process.env.RUNTIME_SMOKE && calls >= 1) {
      calls++;
      req.resume();
      res.writeHead(200, {"Content-Type":"application/json"});
      res.end(JSON.stringify({choices:[{message:{role:"assistant",content:"Test marker"},finish_reason:"stop"}]}));
      return;
    }
    req.resume();
    res.writeHead(200, { "Content-Type": "text/event-stream" });
    calls++;
    if (timelineSmoke) {
      const packet = {choices:[{delta:{content:"Answer " + calls},finish_reason:"stop"}]};
      res.end("data: " + JSON.stringify(packet) + "\n\ndata: [DONE]\n\n");
    } else if (decisions && calls < 3) {
      const [name, input] = calls === 1
        ? ["AskUserQuestion", { question: "Which greeting?" }]
        : ["ExitPlanMode", { plan: "Check the greeting" }];
      const call = {index:0, type:"function", id:"call_" + calls, function:{name, arguments:JSON.stringify(input)}};
      const packet = { choices:[{index:0, delta:{role:"assistant", tool_calls:[call]}, finish_reason:"tool_calls"}] };
      res.end("data: " + JSON.stringify(packet) + "\n\ndata: [DONE]\n\n");
    } else if (calls === (decisions ? 3 : 1)) {
      res.end(
        'data: {"choices":[{"delta":{"content":"Fixture response"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n',
      );
    } else if (!decisions && calls === 2) {
      res.end('data: {"choices":[{"delta":{"content":"Side answer"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
    } else if (!decisions && calls === 3) {
      res.end('data: {"choices":[{"delta":{"content":"Timeline reply"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n');
    } else {
      res.write('data: {"choices":[{"delta":{"content":"Partial reply"}}]}\n\n');
    }
  });
  let child, browser;
  try {
    provider.listen(0, "127.0.0.1");
    await once(provider, "listening");
    fs.mkdirSync(cwd);
    fs.mkdirSync(path.join(cwd, ".conduit"));
    fs.writeFileSync(path.join(cwd, ".conduit", "settings.json"), JSON.stringify({
      hooks: {PreToolUse: [{matcher:"FixtureOnly", hooks:[
        {type:"command", command:"echo fixture-one"}, {type:"command", command:"echo fixture-two"},
      ]}]},
    }));
    fs.mkdirSync(path.join(cwd, "examples"));
    fs.writeFileSync(path.join(cwd, "examples", "nested.txt"), "Nested project file");
    execFileSync("git", ["init", "-q"], { cwd, env });
    fs.writeFileSync(path.join(cwd, "preview.html"),
      '<p>Offline preview</p><script>throw Error("Unexpected script")</script><img src="a"><iframe></iframe><a href="/">x</a>');
    fs.writeFileSync(path.join(cwd, "hello.txt"), "Hello from the workspace\n");
    async function startSidecar() {
      fs.rmSync(file, {force:true});
      child = spawn(binary, ["--serve", "--parent-stdin", "--port-file", file], {
        cwd,
        env,
        stdio: ["pipe", "ignore", "inherit"],
      });
      for (let i = 0; !fs.existsSync(file); i++) {
        assert(child.exitCode === null && i < 200, "Sidecar did not publish its port");
        await delay(50);
      }
      const { port } = JSON.parse(fs.readFileSync(file, "utf8"));
      return port;
    }
    const port = await startSidecar();
    // Both the provider and the workspace are local, disposable fixtures.
    const response = await fetch(`http://127.0.0.1:${port}/api/onboarding/provider`, {
      method: "POST",
      headers: { Authorization: "Bearer " + token, "Content-Type": "application/json" },
      body: JSON.stringify({
        name: "fixture",
        baseUrl: "http://127.0.0.1:" + provider.address().port + "/v1",
        models: ["fixture"],
        defaultModel: "fixture",
      }),
      signal: AbortSignal.timeout(8000),
    });
    assert.equal(response.status, 200);
    if (process.env.RUNTIME_SMOKE) {
      fs.writeFileSync(path.join(cwd,"fixture.go"),"package fixture\n");
      fs.writeFileSync(path.join(cwd,"go.mod"),"module example.org/fixture\n\ngo 1.24\n");
      const post = async (url,body) => {
        const result = await fetch("http://127.0.0.1:"+port+"/api/"+url,{
          method:"POST", headers:{Authorization:"Bearer "+token,"Content-Type":"application/json"},
          body:JSON.stringify(body)
        });
        assert.ok(result.ok,await result.text());
      };
      await post("diagnostics/preference?cwd="+encodeURIComponent(cwd),{kind:"trust",value:cwd,confirmed:true});
      await post("tools",{cwd,action:"add",type:"http",name:"local-router",url:"http://127.0.0.1:"+provider.address().port+"/mcp"});
      await post("tools",{cwd,action:"server",name:"local-router",enabled:true});
    }
    browser = await (process.env.BROWSER === "webkit" ? webkit : chromium).launch({
      executablePath: process.env.PLAYWRIGHT_EXECUTABLE_PATH,
    });
    const activityURL = await exercise(browser, { port, token });
    if (process.env.RUNTIME_SMOKE) {
      const exit = once(child,"exit");
      child.stdin.end();
      await exit;
      const freshPort = await startSidecar();
      const result = await fetch("http://127.0.0.1:"+freshPort+activityURL,{
        headers:{Authorization:"Bearer "+token},signal:AbortSignal.timeout(8000)
      });
      assert.equal(result.status,200);
      const snapshot = await result.json();
      assert.ok(snapshot.modes.teams && snapshot.modes.coordinator && snapshot.modes.ultracode);
      assert.equal(snapshot.modes.isolation,"worktree");
      assert.ok(snapshot.workflows.some(w=>w.cached===1 && w.replayable));
    }
    if (mediaSmoke) {
      const content = JSON.parse(mediaRequest).messages.findLast(m => m.role === "user").content;
      assert.ok(content.some(part => part.image_url?.url === "data:image/png;base64," + pngData));
      assert.ok(content.some(part => part.file?.file_data === "data:application/pdf;base64," + pdfData.toString("base64")));
      assert.equal(calls, 1);
    } else if (timelineSmoke) assert.equal(calls, 5);
    else assert.equal(calls, process.env.RUNTIME_SMOKE ? 2 : decisions ? 3 : process.env.PANES_ONLY ? 0 : 4, "A lost acknowledgement must never replay the prompt");
    console.log("Workspace smoke passed", browser.browserType().name());
  } finally {
    provider.close();
    provider.closeAllConnections();
    await browser?.close();
    if (child && child.exitCode === null && !child.signalCode) {
      const exit = once(child, "exit");
      child.stdin.end();
      const fallback = setTimeout(() => child.kill(), 5000);
      await exit;
      clearTimeout(fallback);
    }
    fs.rmSync(home, { recursive: true, force: true });
  }
}
main().catch((e) => {
  console.error(e);
  process.exitCode = 1;
});
