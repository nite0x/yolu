import {test} from 'node:test';
import assert from 'node:assert/strict';
import path from 'node:path';
import {readFile, writeFile} from 'node:fs/promises';
import {execFile} from 'node:child_process';
import {promisify} from 'node:util';
import {chromium, expect} from '@playwright/test';
import {startBrowserApp} from '../fixtures/browser-app.mjs';

for (const entry of ['browser', 'desktop-chrome']) test(`${entry} reuses unchanged project DOM and resource renders`, {timeout:60000}, async t => {
  assert(process.env.YOLU_TEST_BINARY, 'Build frontend and Go before running this test.');
  const app = await startBrowserApp(path.resolve(process.env.YOLU_TEST_BINARY));
  t.after(() => app.close());
  const worktree = path.join(path.dirname(app.repository), 'retained-worktree');
  await promisify(execFile)('git', ['-C',app.repository,'worktree','add','-b','feature/retention',worktree]);
  await expect.poll(async () => (await app.request('/api/state?refresh=1')).projects.find(project => project.id === app.project.id)?.worktrees.length).toBe(2);
  const browser = await chromium.launch({headless:true, ...(process.env.YOLU_BROWSER_EXECUTABLE ? {executablePath:process.env.YOLU_BROWSER_EXECUTABLE} : {})});
  t.after(() => browser.close());
  const context = await browser.newContext({viewport:{width:1440,height:900}, locale:'zh-CN'});
  if (entry === 'desktop-chrome') {
    const chrome = await readFile(new URL('../../src-tauri/src/window-chrome.js', import.meta.url), 'utf8');
    await context.addInitScript({content:chrome + '("macos");'});
  }
  const page = await context.newPage();
  await page.goto(app.url);
  const nav = page.frameLocator('iframe.workspace-navigation-frame');
  await nav.locator(`[data-collection="project"] [data-conversation-session="${app.sessions[0].id}"]`).click();
  const conversation = page.locator('iframe.workspace-page:visible').contentFrame();
  const editor = conversation.locator('textarea.aui-composer-input');
  await editor.fill('Retain this draft during project refreshes');
  await page.getByRole('button', {name:'项目',exact:true}).click();
  const resource = page.locator('.resource-view:not([hidden]) iframe').contentFrame();
  const project = resource.locator(`[data-action="select-project"][data-id="${app.project.id}"]`);
  await expect(project).toBeVisible();
  await project.focus();
  const projectDOM = await project.evaluate(row => {
    const d = row.ownerDocument, w = d.defaultView;
    const list = d.querySelector('.project-list-scroll'), slot = d.getElementById('projectListFilterSlot'), filters = slot.firstElementChild;
    const observer = new w.MutationObserver(() => {});
    observer.observe(list, {childList:true,subtree:true});
    observer.observe(slot, {childList:true});
    for (let index = 0; index < 5; index++) w.render();
    const result = {reused:row === list.querySelector(`[data-id="${row.dataset.id}"]`), filters:filters === slot.firstElementChild, focused:d.activeElement === row, mutations:observer.takeRecords().length};
    observer.disconnect();
    return result;
  });
  assert.deepEqual(projectDOM, {reused:true,filters:true,focused:true,mutations:0});
  // The resource's first snapshot legitimately updates its persisted view.
  // Finish that handshake before measuring repeated, unchanged layout inputs.
  await expect.poll(async () => (await app.request('/api/settings/pane-layout')).rightPanel?.tabs[0]?.viewState).toBeTruthy();
  const resourceRenders = await page.evaluate(async () => {
    window.dispatchEvent(new Event('resize'));
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    const engine = window.WorkHubLayout.rightPanel, render = engine.render;
    let renders = 0;
    engine.render = (...args) => {renders++; return render(...args);};
    try {
      for (let index = 0; index < 5; index++) {
        window.dispatchEvent(new Event('resize'));
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      }
      return renders;
    } finally {engine.render = render;}
  });
  assert.equal(resourceRenders, 0, 'unchanged layout messages must not rerender the resource subtree');
  await project.click();
  await expect(page.locator('.right-panel-tab')).toHaveCount(2);
  await expect(editor).toHaveValue('Retain this draft during project refreshes');
  await expect(page.locator('.resource-view:not([hidden]) iframe').contentFrame().locator('#projectDetail')).toBeVisible();
  const detail = page.locator('.resource-view:not([hidden]) iframe').contentFrame();
  await expect(detail.locator(`[data-directory-path="${worktree}"] [data-detail-focus="files"]`)).toBeEnabled();
  await expect(detail.locator(`[data-directory-path="${worktree}"] .directory-session-count`)).toHaveText('0 条关联对话');
  const stable = await detail.locator(`[data-directory-path="${worktree}"]`).elementHandle();
  const heading = await detail.locator('.project-detail-heading').elementHandle();
  const body = await detail.locator('.project-detail-body').elementHandle();
  const filePane = await detail.locator('#projectFilesPane').elementHandle();
  const splitter = await detail.locator('#projectFilesResize').elementHandle();
  const changed = await detail.locator(`[data-directory-path="${app.repository}"]`).elementHandle();
  await writeFile(path.join(app.repository, 'README.md'), 'Changed primary checkout\n');
  await expect.poll(async () => {
    await detail.locator('#projectDetail').evaluate(node => node.ownerDocument.defaultView.refresh(true));
    return detail.locator(`[data-directory-path="${app.repository}"] .directory-changes-link`).count();
  }).toBe(1);
  assert(await stable.evaluate(node => node.isConnected && node === [...node.ownerDocument.querySelectorAll('[data-directory-path]')].find(card => card.dataset.directoryPath === node.dataset.directoryPath)));
  for (const [handle, selector] of [[heading,'.project-detail-heading'],[body,'.project-detail-body'],[filePane,'#projectFilesPane'],[splitter,'#projectFilesResize']]) {
    assert(await handle.evaluate((node, selector) => node.isConnected && node === node.ownerDocument.querySelector(selector), selector));
  }
  assert(await changed.evaluate(node => !node.isConnected), 'the changed directory receives its new status');
  t.diagnostic(JSON.stringify({projectDOM,resourceRenders}));
  await page.screenshot({path:`/tmp/yolu-dom-reuse-${entry}.png`});
});
