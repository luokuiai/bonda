import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdtemp, rm, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { setTimeout as delay } from 'node:timers/promises'

const { chromium } = createRequire(import.meta.url)('playwright-core')
const directory = await mkdtemp(join(tmpdir(), 'bonda-browser-'))
const prefix = '/apps/data'
const integrated = process.argv.includes('--integrated')
const authorized = new Map()
const backend = createServer((request, response) => {
  const headers = request.headers
  const path = headers['x-forwarded-uri']
  if (headers.cookie !== 'SESSION=test' || headers['x-bonda-service'] !== 'data' ||
      !path.startsWith(prefix + '/') || path.includes('?') || (integrated && !headers['x-request-id'])) {
    return response.writeHead(403).end()
  }
  authorized.set(headers['x-request-id'] ?? path, path)
  response.writeHead(204, { 'X-Bonda-User': 'test' }).end()
})

async function freePort() {
  const server = createServer().listen(0, '127.0.0.1')
  await once(server, 'listening')
  const { port } = server.address()
  server.close()
  return port
}

async function ready(url) {
  for (let attempt = 0; attempt < 100; attempt++) {
    if (await fetch(url).then(response => response.ok).catch(() => false)) return
    await delay(100)
  }
  throw new Error('Service failed to start')
}

let browser, gateway, datasette
try {
  const database = new DatabaseSync(join(directory, 'sample.db'))
  database.exec("CREATE TABLE fruit(name TEXT); INSERT INTO fruit VALUES ('mango')")
  database.close()
  backend.listen(0, '127.0.0.1')
  await once(backend, 'listening')
  const upstream = `http://127.0.0.1:${await freePort()}`
  datasette = spawn('datasette', ['sample.db', ...integrated ? ['--root'] : [], '--host', '127.0.0.1', '--port', new URL(upstream).port], {
    cwd: directory, stdio: ['ignore', 'pipe', 'ignore']
  })
  let output = ''
  datasette.stdout.on('data', chunk => { output += chunk })
  await ready(upstream)
  const token = output.match(/auth-token\?token=([a-f0-9]+)/)?.[1]
  if (integrated) assert.ok(token)
  const address = `127.0.0.1:${await freePort()}`
  const base = `http://${address}`
  await writeFile(join(directory, 'bonda.yaml'), `auth:
  url: http://127.0.0.1:${backend.address().port}/check
  credential: {type: cookie, name: SESSION}
session:
  allowedOrigins: [${base}]
${integrated ? 'audit: {enabled: true}\nupstreamCookieKeyEnv: BONDA_BROWSER_TEST_KEY' : ''}
services:
  data:
    host: 127.0.0.1
    path: ${prefix}/
    upstream: ${upstream}
    stripPrefix: true
    rewrite: true
    ${integrated ? 'mode: passthrough\n    upstreamCookies: [ds_actor, ds_csrftoken]' : 'mode: gateway_only'}
`)
  gateway = spawn(resolve('bin/bonda'), ['-config', 'bonda.yaml', '-listen', address], {
    cwd: directory, env: { ...process.env, BONDA_BROWSER_TEST_KEY: randomBytes(32).toString('base64') }
  })
  let log = ''
  gateway.stderr.on('data', chunk => { log += chunk })
  await ready(base + '/healthz')
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM })
  const page = await browser.newPage()
  page.setDefaultTimeout(7000)
  const responses = []
  page.on('response', response => responses.push(response))
  await page.context().addCookies([{ name: 'SESSION', value: 'test', url: base }])
  const home = `${base}${prefix}/`
  await page.goto(integrated ? `${home}-/auth-token?token=${token}` : home).catch(() => { throw new Error('Navigation failed') })
  assert.equal(page.url(), home)
  const actor = () => page.evaluate(async path => (await (await fetch(path)).json()).actor?.id, `${prefix}/-/actor.json`)
  if (integrated) assert.equal(await actor(), 'root')
  await page.locator(`a[href="${prefix}/sample/fruit"]`).first().click()
  await page.reload()
  await page.getByText('mango', { exact: true }).first().waitFor()
  assert.ok(await page.evaluate(async path => (await (await fetch(path)).text()).includes('mango'), `${prefix}/sample/fruit.json`))
  if (integrated) {
    await page.goto(`${home}-/logout`)
    await page.locator('form[method="post"] input[type="submit"]').last().click()
    await page.waitForURL(home)
    assert.equal(await actor(), undefined)
    assert.ok(!log.includes(token) && !log.includes('SESSION=test'))
  } else {
    await page.locator('form.filters').evaluate(form => form.requestSubmit())
    await page.waitForLoadState('load')
    await page.getByText('mango', { exact: true }).first().waitFor()
  }
  assert.ok(responses.some(response => response.request().resourceType() === 'stylesheet' && response.ok()))
  for (const response of responses) {
    const path = new URL(response.url()).pathname
    assert.equal(authorized.get(integrated ? response.headers()['x-request-id'] : path), path)
    assert.ok(response.status() < 400, `${path} returned ${response.status()}`)
  }
  await page.context().clearCookies({ name: 'SESSION' })
  assert.equal((await page.goto(`${base}${prefix}/`)).status(), 401)
  console.log(`Datasette passed, ${responses.length - 1} authorized responses, integrated=${integrated}`)
} finally {
  await browser?.close()
  gateway?.kill()
  datasette?.kill()
  backend.close()
  await rm(directory, { recursive: true, force: true })
}
