import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'

// Reuse the browser tooling installed by the Lighthouse CI job so generated Apps need no test dependencies.
const requireBrowser = createRequire(new URL('../../../lighthouseui/frontend/package.json', import.meta.url))
const { chromium } = requireBrowser('playwright-core')
const dist = new URL('../../../templates/starter-kits/react/frontend/dist/', import.meta.url)
const origin = 'http://starter.test'
let browser
before(async () => {
  browser = await chromium.launch(process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : { channel: 'chrome' })
})
after(() => browser?.close())

async function starter(t, width) {
  const page = await browser.newPage({ viewport: { width, height: 844 }, reducedMotion: 'reduce' })
  t.after(() => page.close())
  page.setDefaultTimeout(5000)
  await page.route('**/*', route => {
    const url = new URL(route.request().url())
    if (url.origin !== origin) return route.abort()
    if (url.pathname === '/api/v1/auth/me') {
      return route.fulfill({ json: { ok: true, user: { id: '1', username: 'alex', email: 'alex@example.test' } } })
    }
    const path = route.request().isNavigationRequest() ? 'index.html' : url.pathname.slice(1)
    return route.fulfill({ path: fileURLToPath(new URL(path, dist)) })
  })
  return page
}

for (const width of [320, 390, 768, 1440]) {
  test(`starter keeps page titles visible and opens at the top at ${width}px`, async t => {
    const page = await starter(t, width)
    for (const path of ['/', '/settings/profile', '/settings/appearance', '/components/overview', '/components/forms', '/components/navigation', '/components/overlays', '/components/data']) {
      await page.goto(origin + path)
      await page.locator('.content h1').first().waitFor()
      await page.evaluate(() => document.fonts.ready)
      const title = page.locator('[data-slot="breadcrumb-page"]')
      assert.ok(await title.isVisible(), path)
      assert.ok((await page.title()).startsWith(await title.innerText()), path)
      assert.deepEqual(await page.evaluate(() => [scrollX, scrollY, document.documentElement.scrollWidth]), [0, 0, width], path)
    }
  })
}

test('component examples open on demand and support keyboard selection', async t => {
  const page = await starter(t, 390)
  await page.goto(origin + '/components/forms')
  await page.getByRole('button', { name: 'View code for input.tsx' }).click()
  assert.match(await page.locator('dialog pre, [role="dialog"] pre').innerText(), /function Input/)
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'React starter' }).click()
  await page.getByPlaceholder('Search starters...').fill('api')
  await page.keyboard.press('Enter')
  await page.getByRole('button', { name: 'API only' }).waitFor()
  await page.goto(origin + '/components/navigation')
  await page.getByRole('button', { name: 'Find a page' }).click()
  await page.getByPlaceholder('Search pages...').fill('profile')
  await page.keyboard.press('Enter')
  await page.waitForURL(origin + '/settings/profile')
})
