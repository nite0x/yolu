import assert from "node:assert/strict"
import {createRequire} from "node:module"
import {test} from "node:test"
import {build} from "esbuild"
import {
  configurationDefaults,
  scopeIdentity,
  validSyncInterval,
} from "../frontend/features/settings/model/issue-sources"

const {JSDOM, VirtualConsole} = createRequire(import.meta.url)("jsdom")
const output = build({
  stdin: {
    contents: `import {createRoot} from 'react-dom/client'; import {flushSync} from 'react-dom';
      import {IssueSourceSettings} from './frontend/features/settings/ui/issue-sources';
      window.root = createRoot(document.getElementById('pane'));
      window.mount = () => flushSync(() => window.root.render(<IssueSourceSettings host={window.host} environment="local" readOnly={false} />));`,
    resolveDir: process.cwd(),
    loader: "tsx",
  },
  bundle: true,
  write: false,
  format: "iife",
  jsx: "automatic",
  define: {"process.env.NODE_ENV": '"production"'},
})
const settle = () => new Promise((resolve) => setTimeout(resolve, 25))
async function fixture() {
  const dom = new JSDOM('<div id="pane"></div>', {
    runScripts: "outside-only",
    pretendToBeVisual: true,
    virtualConsole: new VirtualConsole(),
  })
  const w = dom.window
  const requests: {path: string; options: RequestInit & {environment?: string}}[] = []
  const providers = [
    {
      id: "community.fixture",
      name: "Fixture source",
      version: "1",
      protocol_version: 1,
      capabilities: ["issue.read"],
      configuration: {properties: {region: {type: "string", default: "test-region"}}},
    },
  ]
  w.host = {
    context: () => ({view: "settings"}),
    request: async (path: string, options: RequestInit & {environment?: string} = {}) => {
      requests.push({path, options})
      if (path === "/api/issue-providers") return {providers}
      if (path === "/api/issue-connections")
        return options.method === "POST" ? {id: "saved"} : {connections: []}
      if (path === "/api/issue-scopes") return {scopes: []}
      if (path === "/api/issue-sync-states") return {sync_states: []}
      if (path === "/api/issue-plugins") return options.method === "POST" ? {id: "installed"} : {plugins: []}
      throw new Error(`Unexpected fixture request ${path}`)
    },
  }
  w.eval((await output).outputFiles[0].text)
  w.mount()
  await settle()
  return {
    dom,
    w,
    requests,
    close: () => {
      w.root.unmount()
      w.close()
    },
  }
}

function change(w: Window & typeof globalThis, element: HTMLInputElement | HTMLSelectElement, value: string) {
  const prototype =
    element.tagName === "SELECT" ? w.HTMLSelectElement.prototype : w.HTMLInputElement.prototype
  Object.getOwnPropertyDescriptor(prototype, "value")?.set?.call(element, value)
  element.dispatchEvent(new w.Event(element.tagName === "SELECT" ? "change" : "input", {bubbles: true}))
}

test("source identity keeps repository/team scopes distinct and sync intervals accept manual scheduling", () => {
  assert.notEqual(
    scopeIdentity({kind: "project", external_id: "same"}),
    scopeIdentity({kind: "team", external_id: "same"}),
  )
  assert.deepEqual(
    configurationDefaults({
      id: "p",
      name: "Provider",
      version: "1",
      protocol_version: 1,
      capabilities: [],
      configuration: {
        properties: {region: {default: "eu"}, optional: {type: "string"}, enabled: {default: false}},
      },
    }),
    {region: "eu", enabled: false},
  )
  for (const value of ["0", "30", "300", "86400"]) assert.equal(validSyncInterval(value), true)
  for (const value of ["", "-1", "29", "1.5", "1e3", "86401", "Infinity"])
    assert.equal(validSyncInterval(value), false)
})

test("connection form sends a transient token only to its selected environment and preserves provider defaults", async () => {
  const {w, requests, close} = await fixture()
  try {
    change(w, w.document.querySelector("#issueCredentialMode"), "token")
    await settle()
    const name = w.document.querySelector("#issueSourceName")
    const token = w.document.querySelector("#issueSourceToken")
    change(w, name, "Example connection")
    change(w, token, "fixture-sensitive-token")
    const form = token.closest("form")
    form.dispatchEvent(new w.Event("submit", {bubbles: true, cancelable: true}))
    assert.equal(token.value, "")
    await settle()
    const request = requests.find(
      (request) => request.path === "/api/issue-connections" && request.options.method === "POST",
    )
    assert(request)
    assert.equal(request.options.environment, "local")
    const body = JSON.parse(String(request.options.body))
    assert.equal(body.token, "fixture-sensitive-token")
    assert.equal(body.provider_id, "community.fixture")
    assert.equal(body.allow_write, false)
    assert.deepEqual(body.config, {region: "test-region"})
    assert.equal(w.document.documentElement.outerHTML.includes("fixture-sensitive-token"), false)
  } finally {
    close()
  }
})

test("plugin registration needs explicit trust and transmits the local manifest selection", async () => {
  const {w, requests, close} = await fixture()
  try {
    const manifest = w.document.querySelector("#issuePluginManifest")
    const form = manifest.closest("form")
    const submit = form.querySelector('button[type="submit"]')
    assert.equal(submit.disabled, true)
    change(w, manifest, "/local/provider/manifest.json")
    await settle()
    assert.equal(submit.disabled, true)
    form.querySelector('input[type="checkbox"]').click()
    await settle()
    assert.equal(submit.disabled, false)
    form.dispatchEvent(new w.Event("submit", {bubbles: true, cancelable: true}))
    await settle()
    const request = requests.find(
      (request) => request.path === "/api/issue-plugins" && request.options.method === "POST",
    )
    assert(request)
    assert.deepEqual(JSON.parse(String(request.options.body)), {
      manifest_path: "/local/provider/manifest.json",
      trusted: true,
    })
    assert(w.document.body.textContent.includes("沙箱隔离"))
  } finally {
    close()
  }
})

test("source configuration navigation focuses its settings section without replacing the page", async () => {
  const output = await build({
    stdin: {
      contents: `import {setupSettingsNavigation} from './frontend/features/settings/ui/navigation'; setupSettingsNavigation();`,
      resolveDir: process.cwd(),
      loader: "ts",
    },
    bundle: true,
    write: false,
    format: "iife",
    define: {"process.env.NODE_ENV": '"production"'},
  })
  const dom = new JSDOM(
    '<div id="settingsPage"><nav><button data-settings-section="settings-general">General</button><button data-settings-section="settings-issue-sources">Sources</button></nav><div class="settings-sections"><section class="settings-section" id="settings-issue-sources"><h2 id="settings-issue-sources-title" tabindex="-1">Sources</h2></section></div></div>',
    {
      runScripts: "outside-only",
      pretendToBeVisual: true,
      url: "http://localhost/#/settings?section=issue-sources",
    },
  )
  const w = dom.window
  try {
    let scrolled = 0
    w.HTMLElement.prototype.scrollIntoView = () => {
      assert.fail("Settings navigation must not scroll ancestor documents")
    }
    w.document.querySelector(".settings-sections").scrollTo = () => {
      scrolled++
    }
    w.eval(output.outputFiles[0].text)
    await settle()
    assert.equal(w.document.activeElement.id, "settings-issue-sources-title")
    assert.equal(
      w.document
        .querySelector('[data-settings-section="settings-issue-sources"]')
        .getAttribute("aria-current"),
      "location",
    )
    assert.equal(w.location.hash, "#/settings?section=issue-sources")
    assert.equal(scrolled, 1)
    w.dispatchEvent(new w.Event("pagehide"))
    w.dispatchEvent(new w.Event("workhub:route-read"))
    await settle()
    assert.equal(scrolled, 1)
  } finally {
    w.close()
  }
})
