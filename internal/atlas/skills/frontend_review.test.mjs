// Run with node --test to exercise the same browser and dependency setup as an installed skill.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

test('sidebar review checks navigation and collapsed content', async t => {
  const output = await mkdtemp(join(tmpdir(), 'atlas-sidebar-'))
  t.after(() => rm(output, { recursive: true, force: true }))
  const pages = {
    '/header': '<header>Journal</header>',
    '/custom': '<aside data-slot="sidebar"><a href="/">Home</a></aside>',
    '/vue': '<aside data-slot="sidebar"><a data-sidebar="menu-button" href="/">Home</a></aside>',
    '/templ': `<button data-gf-sidebar-toggle onclick="document.body.classList.add('sidebar-collapsed')">Collapse</button>
      <aside id="app-sidebar" style="height:0"><nav style="position:fixed;width:180px">
        <a href="/">Home</a><div id="progress">Completed</div>
      </nav></aside>
      <style>.sidebar-collapsed #progress {width:32px;overflow:hidden}</style>`,
  }
  const server = createServer((req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<!doctype html><html lang="en"><title>Demo</title><body><main><h1>Demo</h1></main>${pages[req.url] || ''}</body></html>`)
  })
  server.listen(0, '127.0.0.1')
  await once(server, 'listening')
  t.after(() => server.close())
  const script = fileURLToPath(new URL('./frontend/ui-quality-gates/review.mjs', import.meta.url))
  const origin = 'http://127.0.0.1:' + server.address().port
  const child = spawn(process.execPath, [script, origin, output, '--sidebar', ...Object.keys(pages)], { stdio: 'inherit' })
  const [code] = await once(child, 'exit')
  assert.equal(code, 1)
  const results = JSON.parse(await readFile(join(output, 'review.json'), 'utf8'))
  const desktop = path => results.find(r => r.url === origin + path && r.width === 1440)
  assert.ok(desktop('/header').issues.includes('Missing starter sidebar'))
  assert.ok(desktop('/custom').issues.includes('Missing SidebarMenuButton links'))
  assert.equal(desktop('/vue').sidebar.menuButtons, 1)
  assert.deepEqual(desktop('/vue').issues, [])
  assert.ok(desktop('/templ').issues.includes('Clipped text in collapsed sidebar at div#progress'))
  assert.ok(desktop('/templ').sidebar.collapsedFile)
})
