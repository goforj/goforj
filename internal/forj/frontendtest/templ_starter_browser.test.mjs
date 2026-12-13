import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { after, before, test } from 'node:test'
import { setTimeout as delay } from 'node:timers/promises'

const requireBrowser = createRequire(new URL('../../../lighthouseui/frontend/package.json', import.meta.url))
const { chromium } = requireBrowser('playwright-core')
const port = process.env.TEMPL_TEST_PORT || '39473'
const origin = 'http://127.0.0.1:' + port
let server
let browser

before(async () => {
  const cwd = process.env.TEMPL_TEST_PROJECT
  assert.ok(cwd, 'Set TEMPL_TEST_PROJECT to a built web_ui project with the templ_htmx starter')
  server = spawn(join(cwd, 'bin/app'), ['http:serve'], {
    cwd, env: { ...process.env, PORT: port }, stdio: 'inherit',
  })
  let ready = false
  for (let i = 0; i < 100; i++) {
    assert.equal(server.exitCode, null, 'starter exited before it was ready')
    ready = await fetch(origin).then(r => r.ok, () => false)
    if (ready) break
    await delay(100)
  }
  assert.ok(ready, 'starter did not become ready')
  browser = await chromium.launch(process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : { channel: 'chrome' })
})
after(async () => {
  server?.kill()
  await browser?.close()
})

async function dashboard(t, options = {}) {
  const page = await browser.newPage(options)
  t.after(() => page.close())
  page.setDefaultTimeout(10000)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  t.after(() => assert.deepEqual(errors, []))
  await page.goto(origin)
  return page
}

async function visit(page, path) {
  await page.locator('aside a[href="' + path + '"]').first().click()
  await page.waitForURL(origin + path)
  await page.locator('body.htmx-settling').waitFor({ state: 'detached' })
}

test('Back restores the search and results together without a history entry per keystroke', async t => {
  const page = await dashboard(t)
  const input = page.locator('#post-query')
  const length = await page.evaluate(() => history.length)
  await input.fill('river')
  await page.waitForURL(origin + '/?q=river')
  await page.waitForFunction(() => document.querySelectorAll('#post-list li').length === 1)
  assert.equal(await input.evaluate(el => document.activeElement === el), true)
  assert.equal(await page.evaluate(() => history.length), length)
  await visit(page, '/components/overview')
  await page.goBack()
  await page.waitForURL(origin + '/?q=river')
  assert.equal(await input.inputValue(), 'river')
  assert.equal(await page.locator('#post-list li').count(), 1)
  await input.fill('')
  await page.waitForFunction(() => document.querySelectorAll('#post-list li').length === 3)
})

test('boosted visits do not accumulate document handlers', async t => {
  const page = await dashboard(t)
  const session = await page.context().newCDPSession(page)
  const { result } = await session.send('Runtime.evaluate', { expression: 'document' })
  async function countAfterVisit() {
    await visit(page, '/components/overview')
    await visit(page, '/components/navigation')
    await page.locator('[data-gf-context-surface]').click({ button: 'right' })
    await page.locator('[data-gf-context-menu]').waitFor()
    await page.keyboard.press('Escape')
    await page.locator('[data-gf-context-menu]').waitFor({ state: 'hidden' })
    await visit(page, '/')
    const { listeners } = await session.send('DOMDebugger.getEventListeners', { objectId: result.objectId })
    return listeners.filter(event => ['click', 'keydown'].includes(event.type)).length
  }
  const initial = await countAfterVisit()
  assert.equal(await countAfterVisit(), initial)
})

test('native search works on mobile without JavaScript', async t => {
  const page = await dashboard(t, { javaScriptEnabled: false, viewport: { width: 390, height: 844 } })
  await page.fill('#post-query', 'river')
  await page.press('#post-query', 'Enter')
  await page.waitForURL(origin + '/?q=river')
  assert.equal(await page.locator('#post-list li').count(), 1)
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
})

test('a failed search keeps the last results and allows retry', async t => {
  const page = await dashboard(t)
  const input = page.locator('#post-query')
  const error = page.locator('[role="search"] [role="alert"]')
  await input.fill('river')
  await page.waitForURL(origin + '/?q=river')
  await page.route('**/?q=garden', route => route.fulfill({ status: 503 }), { times: 1 })
  await input.fill('garden')
  await error.waitFor()
  assert.match(await page.locator('#post-list').innerText(), /river/)
  assert.equal(page.url(), origin + '/?q=river')
  await page.getByRole('button', { name: 'Search', exact: true }).click()
  await page.waitForURL(origin + '/?q=garden')
  await error.waitFor({ state: 'hidden' })
  assert.match(await page.locator('#post-list').innerText(), /garden/)
})

test('reopening the command menu clears the previous filter', async t => {
  const page = await dashboard(t)
  const search = page.getByRole('combobox', { name: 'Search commands' })
  await page.keyboard.press('Control+k')
  await search.fill('no such command')
  await page.keyboard.press('Escape')
  await page.keyboard.press('Control+k')
  await page.locator('#gf-command-menu a[href="/"]').waitFor()
  assert.equal(await search.inputValue(), '')
})

test('the component disclosure works independently of navigation and survives boosted visits', async t => {
  const page = await dashboard(t)
  const brand = await page.locator('.team-switcher-label').innerText()
  assert.ok(brand)
  assert.equal(await page.title(), 'Dashboard · ' + brand)
  const toggle = page.getByRole('button', { name: 'Toggle components' })
  const links = page.locator('#component-links')
  assert.equal(await links.isVisible(), false)
  await toggle.press('Enter')
  assert.equal(await links.isVisible(), true)
  assert.equal(page.url(), origin + '/')
  await visit(page, '/components/forms')
  assert.equal(await toggle.getAttribute('aria-expanded'), 'true')
  await toggle.click()
  assert.equal(await links.isVisible(), false)
  await toggle.click()
  await page.evaluate(() => window.scrollTo(0, 750))
  await visit(page, '/components/navigation')
  await page.waitForFunction(() => window.scrollY === 0)
  assert.equal(await page.locator('.breadcrumb-page').innerText(), 'Navigation')
  await page.getByRole('button', { name: 'Toggle sidebar' }).click()
  assert.equal(await toggle.isVisible(), false)
  assert.equal(await links.isVisible(), false)
})

test('gallery pages open at the top and fit beside the sidebar or on a phone', async t => {
  const page = await dashboard(t)
  for (const width of [320, 390, 768, 1024, 1360]) {
    await page.setViewportSize({ width, height: 844 })
    for (const name of ['overview', 'forms', 'navigation', 'overlays', 'data']) {
      await page.goto(origin + '/components/' + name)
      await page.locator('main h1').waitFor()
      const size = await page.evaluate(() => [document.documentElement.scrollWidth, scrollY])
      assert.deepEqual(size, [width, 0], name + ' at ' + width)
    }
  }
})

test('billing fields reset independently of the order controls', async t => {
  const page = await dashboard(t)
  await page.goto(origin + '/components/forms')
  const name = page.getByLabel('Name on Card')
  await name.fill('Alex')
  await page.getByRole('button', { name: 'Increase seats' }).click()
  await page.getByRole('button', { name: 'Reset fields' }).click()
  assert.equal(await name.inputValue(), '')
  assert.equal(await page.locator('[data-gf-seat-summary]').innerText(), '9')
})
