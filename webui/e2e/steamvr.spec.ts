import { readFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';
import { mockAPI } from './api';

const panel = readFileSync(new URL('../../cmd/swd-vr/panel.js', import.meta.url), 'utf8');

test.beforeEach(async ({ page }) => {
  await mockAPI(page, { libraryView: 'list' });
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.addInitScript('window.chrome.webview = { postMessage() {}, addEventListener() {} };\n' + panel);
});

async function choose(page: Page, name: string, label: string, value: string) {
  const field = page.getByRole('combobox', { name, exact: true });
  await field.scrollIntoViewIfNeeded();
  const before = await field.boundingBox();
  await field.click();
  const option = page.getByRole('option', { name: label, exact: true });
  await expect(option).toBeInViewport({ ratio: 1 });
  await option.click();
  await expect(field).toHaveValue(value);
  expect(await field.boundingBox()).toEqual(before);
}

test('SteamVR library filter opens inside the page and submits the selected value', async ({ page }) => {
  await page.goto('/#/library');
  await choose(page, '筛选', '已保存视频', 'saved');
  await choose(page, '筛选', '缺失视频', 'missing');
  const query = page.waitForRequest(request => {
    const url = new URL(request.url());
    return url.pathname === '/api/library' && url.searchParams.get('filter') === 'missing';
  });
  await page.getByRole('button', { name: '查找', exact: true }).click();
  await query;
});

test('SteamVR proxy source stays in place when the selected text changes', async ({ page }) => {
  await page.goto('/#network-proxy');
  await page.getByRole('radio', { name: '内置 Mihomo', exact: true }).check();
  await choose(page, '配置来源', 'Base64', 'base64');
  await choose(page, '配置来源', 'URL', 'url');
});

test('SteamVR settings keep full-width selects stable with short and long labels', async ({ page }) => {
  await page.goto('/#/settings');
  await choose(page, '主题', '深色', 'dark');
  await choose(page, '程序日志级别', '关闭', 'off');
  await choose(page, '程序日志级别', '警告及错误（Warn）', 'warn');
});
