import assert from 'node:assert/strict';
import path from 'node:path';
import {readFile, mkdir} from 'node:fs/promises';
import {test} from 'node:test';
import {chromium, expect} from '@playwright/test';
import {startBrowserApp} from '../fixtures/browser-app.mjs';

for (const platform of ['browser', 'macos']) test(`${platform} settings links scroll content without displacing the header or navigator`, {timeout:90000}, async t => {
  assert(process.env.YOLU_TEST_BINARY, 'Build frontend assets and Go first.');
  const app = await startBrowserApp(path.resolve(process.env.YOLU_TEST_BINARY));
  t.after(() => app.close());
  const browser = await chromium.launch({headless:true, ...(process.env.YOLU_BROWSER_EXECUTABLE ? {executablePath:process.env.YOLU_BROWSER_EXECUTABLE} : {})});
  t.after(() => browser.close());
  const context = await browser.newContext({viewport:{width:2293,height:1262},locale:'zh-CN'});
  if (platform === 'macos') {
    const script = await readFile(new URL('../../src-tauri/src/window-chrome.js',import.meta.url),'utf8');
    await context.addInitScript({content:`window.__TAURI_INTERNALS__ = {invoke:() => Promise.resolve(false)};${script}("macos");`});
  }
  const page = await context.newPage();
  await page.goto(app.url);
  const nav = page.frameLocator('.workspace-navigation-frame');
  await nav.locator(`[data-conversation-session="${app.sessions[0].id}"]`).first().click();
  const reader = page.locator('iframe.workspace-page:visible');
  const editor = reader.contentFrame().locator('textarea.aui-composer-input');
  await editor.fill('Retain my conversation while configuring issue sources');
  const retained = await reader.elementHandle();
  await page.locator('.window-destinations [data-view="issues"]').click();
  const issues = page.locator('.resource-view:not([hidden]) iframe').contentFrame();
  await expect(issues.locator('#issueListSearch')).toBeVisible();
  assert(await issues.locator('#issueListSearch').evaluate(input => {
    const bounds = input.getBoundingClientRect();
    const icon = input.parentElement.querySelector('svg').getBoundingClientRect();
    return bounds.left + Number.parseFloat(getComputedStyle(input).paddingLeft) >= icon.right + 6;
  }), 'Issue search text must clear its search icon');
  await issues.getByRole('button',{name:'来源设置',exact:true}).click();
  const settings = page.locator('#page-workspace').contentFrame();
  const checkSection = async id => {
    const heading = settings.locator(`#${id}-title`);
    await expect(heading).toBeInViewport();
    await expect(settings.getByRole('heading',{name:'设置',exact:true})).toBeInViewport();
    await expect(settings.locator(`[data-settings-section="${id}"]`)).toBeInViewport();
    const geometry = await settings.locator('body').evaluate(() => ({
      rootScroll:[scrollX,scrollY],
      clippedScroll:['body','.shell','main','#settingsPage','.settings-shell','.settings-layout'].map(selector => {
        const node = document.querySelector(selector);
        return [node.scrollLeft,node.scrollTop];
      }),
      header:document.querySelector('.desktop-pane-header').getBoundingClientRect().top,
      overflow:document.documentElement.scrollWidth > innerWidth,
    }));
    assert.deepEqual(geometry.rootScroll,[0,0]);
    assert(geometry.clippedScroll.every(([left,top]) => left === 0 && top === 0),JSON.stringify(geometry));
    assert.equal(geometry.header,0);
    assert.equal(geometry.overflow,false);
    assert.equal(await page.evaluate(() => scrollX || scrollY),0);
  };
  await checkSection('settings-issue-sources');
  for (const viewport of [{width:2293,height:1262},{width:1440,height:900},{width:760,height:900}]) {
    await page.setViewportSize(viewport);
    if (viewport.width === 760) await page.getByRole('button',{name:'收起右侧面板',exact:true}).click();
    for (const id of ['settings-general','settings-conversation','settings-issue-sources','settings-diagnostics','settings-general']) {
      await settings.locator(`[data-settings-section="${id}"]`).click();
      await checkSection(id);
    }
    const directory = process.env.YOLU_TEST_ARTIFACT_DIR;
    if (directory) {
      await mkdir(directory,{recursive:true});
      await page.screenshot({path:path.join(directory,`settings-${platform}-${viewport.width}.png`)});
    }
  }
  await page.locator('.window-sidebar-footer [data-view="settings"]').click();
  await expect(editor).toHaveValue('Retain my conversation while configuring issue sources');
  assert(await retained.evaluate(node => node.isConnected && !node.hidden));
  await page.locator('.window-sidebar-footer [data-view="settings"]').click();
  await expect(settings.getByRole('heading',{name:'设置',exact:true})).toBeInViewport();
});
