// Run against a disposable local build. Captures may contain private application data.
import { createRequire } from 'node:module'
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { resolve, dirname, join } from 'node:path'
import { tmpdir } from 'node:os'
import { execFileSync } from 'node:child_process'

const [base, output, ...paths] = process.argv.slice(2)
const requireSidebar = paths[0] === '--sidebar'
if (requireSidebar) paths.shift()
if (!base || !output || !paths.length) throw Error('Usage: node review.mjs BASE OUTPUT [--sidebar] / [PATH...]')
const origin = new URL(base)
if (!['http:', 'https:'].includes(origin.protocol) ||
    !['localhost', '127.0.0.1', '[::1]'].includes(origin.hostname) ||
    origin.username || origin.password) throw Error('Use a loopback HTTP server without credentials')
const urls = paths.map(path => {
  const url = new URL(path, origin)
  if (url.origin !== origin.origin || url.username || url.password) throw Error('Use same-origin paths')
  return url.href
})
const offline = process.env.ATLAS_UI_OFFLINE === '1' || process.env.npm_config_offline === 'true'
let temporary, browser
const results = []

async function dependencies() {
  const require = createRequire(resolve('package.json'))
  const paths = [process.cwd(), resolve('cmd/app/frontend')]
  const locate = loader => ({
    playwright: loader.resolve('playwright', { paths }),
    axe: loader.resolve('axe-core/axe.min.js', { paths }),
  })
  try {
    return locate(require)
  } catch (err) {
    if (err.code !== 'MODULE_NOT_FOUND' || offline) throw err
  }
  // An isolated install keeps review dependencies out of the App and its lockfile.
  temporary = await mkdtemp(join(tmpdir(), 'atlas-ui-'))
  const lock = await readFile(new URL('tools-lock.json', import.meta.url), 'utf8')
  await writeFile(join(temporary, 'package-lock.json'), lock)
  await writeFile(join(temporary, 'package.json'), JSON.stringify(JSON.parse(lock).packages['']))
  console.log('Preparing pinned Playwright and axe-core in a temporary directory')
  const args = ['ci', '--include=dev', '--ignore-scripts', '--no-audit', '--no-fund', '--prefer-offline']
  const windows = process.platform === 'win32'
  execFileSync(windows ? 'npm.cmd' : 'npm', args, { cwd: temporary, stdio: 'inherit', shell: windows })
  paths.unshift(temporary)
  return locate(require)
}

async function launch(playwright) {
  const { chromium } = createRequire(import.meta.url)(playwright)
  try {
    return await chromium.launch({ channel: 'chrome' })
  } catch {
    try {
      return await chromium.launch()
    } catch (err) {
      if (offline || !err.message.includes("Executable doesn't exist")) throw err
      console.log('Preparing Playwright Chromium in the browser cache')
      execFileSync(process.execPath, [join(dirname(playwright), 'cli.js'), 'install', 'chromium', '--only-shell'], { stdio: 'inherit' })
      return chromium.launch()
    }
  }
}

// A closed mobile drawer can be absent from the DOM. Check the navigation
// contract on desktop and exercise the starter trigger after the initial scan.
async function reviewSidebar(page, result, output) {
  const { sidebar, width, issues } = result
  if (width < 1024) return
  // Basecoat positions the nav inside a zero-height aside. A shadcn
  // offcanvas wrapper shrinks to zero width after the trigger is clicked.
  const shell = page.locator('[data-slot="sidebar"], #app-sidebar').first()
  const templ = await shell.count() > 0 && await shell.getAttribute('id') === 'app-sidebar'
  const visible = templ ? shell.locator('nav').first() : shell
  if (!await visible.isVisible()) {
    if (requireSidebar) issues.push('Missing starter sidebar')
    return
  }
  // Vue's as-child composition may replace data-slot while preserving data-sidebar.
  const links = shell.locator(templ
    ? 'nav a[href]'
    : 'a[href]:is([data-sidebar="menu-button"], [data-slot="sidebar-menu-button"])')
  if (!await links.count() && (requireSidebar || await shell.locator('a[href]').count())) {
    issues.push(templ ? 'Missing sidebar navigation links' : 'Missing SidebarMenuButton links')
  }
  const trigger = page.locator(templ
    ? '[data-gf-sidebar-toggle]:visible'
    : '[data-slot="sidebar-trigger"]:visible').first()
  if (!await trigger.count()) return
  const collapsed = node => node.dataset.state === 'collapsed' || !!node.closest('.sidebar-collapsed')
  if (!await shell.evaluate(collapsed)) {
    await trigger.click({ timeout: 3000 })
    await page.waitForFunction(collapsed, await shell.elementHandle(), { timeout: 3000 })
  }
  sidebar.collapsedFile = result.file.replace('.png', '-collapsed.png')
  await page.screenshot({ path: resolve(output, sidebar.collapsedFile), animations: 'disabled' })
  if (await shell.getAttribute('data-collapsible') === 'offcanvas') return
  const clipped = await shell.evaluate(node => {
    for (const el of node.querySelectorAll('*')) {
      if (el.clientWidth <= 1 || el.scrollWidth <= el.clientWidth + 1) continue
      if (!el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) continue
      const style = getComputedStyle(el)
      if (style.textOverflow === 'ellipsis' || style.overflowX === 'auto' || style.overflowX === 'scroll') continue
      if (Array.from(el.childNodes).some(child => child.nodeType === Node.TEXT_NODE && child.textContent.trim())) {
        return el.tagName.toLowerCase() + (el.id ? '#' + el.id : '')
      }
    }
  })
  if (clipped) issues.push('Clipped text in collapsed sidebar at ' + clipped)
}

await mkdir(output, { recursive: true, mode: 0o700 })
try {
  const { playwright, axe } = await dependencies()
  browser = await launch(playwright)
  for (const [index, url] of urls.entries()) {
    for (const width of [320, 390, 768, 820, 960, 1024, 1440, 1920]) {
      const page = await browser.newPage({ viewport: { width, height: width < 600 ? 844 : 960 } })
      const file = index + '-' + width + '.png'
      const issues = []
      const result = { url, width, file, issues }
      results.push(result)
      page.on('pageerror', err => issues.push(err.message))
      page.on('response', response => {
        if (response.status() >= 400) issues.push(response.status() + ' ' + new URL(response.url()).pathname)
      })
      page.on('requestfailed', req => {
        if (req.failure()?.errorText !== 'net::ERR_ABORTED') issues.push('Request failed: ' + new URL(req.url()).pathname)
      })
      try {
        await page.addInitScript(() => {
          let start = 0, last = 0, sum = 0
          window.__atlasCLS = 0
          new PerformanceObserver(list => {
            for (const entry of list.getEntries()) {
              if (entry.hadRecentInput) continue
              if (!sum || entry.startTime - last >= 1000 || entry.startTime - start >= 5000) {
                start = entry.startTime
                sum = 0
              }
              last = entry.startTime
              sum += entry.value
              window.__atlasCLS = Math.max(window.__atlasCLS, sum)
            }
          }).observe({ type: 'layout-shift', buffered: true })
        })
        await page.goto(url, { timeout: 15000 })
        await page.waitForLoadState('networkidle', { timeout: 4000 }).catch(() => {})
        result.finalURL = page.url()
        if (new URL(result.finalURL).origin !== origin.origin) throw Error('Page left the local App')
        await page.evaluate(() => document.fonts.ready)
        await page.screenshot({ path: resolve(output, file), animations: 'disabled' })
        result.sidebar = await page.evaluate(() => ({
          shells: document.querySelectorAll('[data-slot="sidebar"], #app-sidebar').length,
          navigationLinks: document.querySelectorAll('#app-sidebar nav a[href]').length,
          menuButtons: document.querySelectorAll('[data-sidebar="menu-button"], [data-slot="sidebar-menu-button"]').length,
        }))
        await page.addScriptTag({ path: axe })
        issues.push(...await page.evaluate(async () => {
          const errors = []
          if (document.documentElement.scrollWidth > innerWidth + 1) errors.push('Page overflow')
          if (!document.body.innerText.trim() && !document.querySelector('canvas,svg,img,video')) errors.push('Empty page')
          if (window.__atlasCLS > 0.1) errors.push('CLS ' + window.__atlasCLS)
          for (const image of document.images) {
            if (image.complete && !image.naturalWidth) errors.push('Broken image: ' + image.alt)
          }
          const values = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']
          const scan = await window.axe.run(document, { runOnly: { type: 'tag', values } })
          for (const rule of scan.violations) {
            errors.push({ rule: rule.id, nodes: rule.nodes.map(n => [n.target, n.failureSummary]) })
          }
          return errors
        }))
        await reviewSidebar(page, result, output)
      } catch (error) {
        issues.push(error.message)
      } finally {
        await page.close()
      }
      console.log(file, issues.length, 'findings')
      if (issues.length) process.exitCode = 1
    }
  }
} finally {
  try {
    await browser?.close()
  } finally {
    if (temporary) await rm(temporary, { recursive: true, force: true })
  }
  await writeFile(resolve(output, 'review.json'), JSON.stringify(results, null, 2), { mode: 0o600 })
}
