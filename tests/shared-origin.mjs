import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { createServer, request } from 'node:http'
import { createServer as createSecureServer } from 'node:https'
import { createRequire } from 'node:module'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const { chromium } = createRequire(import.meta.url)('playwright-core')
const directory = await mkdtemp(join(tmpdir(), 'bonda-origin-'))
const ip = '127.0.0.1'
const control = '/_bonda/api/v1/services/reports/session'
const app = '/apps/reports/'

async function listen(server) {
  server.listen(0, ip)
  await once(server, 'listening')
  return server.address().port
}

const backend = createServer((incoming, response) => {
  if (incoming.url === '/check') {
    if (incoming.headers['x-auth-token'] !== 'test' || incoming.headers['x-bonda-service'] !== 'reports') {
      return response.writeHead(403).end()
    }
    return response.writeHead(204, { 'X-Bonda-User': 'reader' }).end()
  }
  if (incoming.headers['x-remote-user'] !== 'reader') return response.writeHead(403).end()
  if (incoming.url === app) {
    return response.writeHead(200, { 'Content-Type': 'text/html' }).end(
      `<output></output><script>fetch('api').then(res => res.text()).then(text => document.querySelector('output').textContent = text)</script>`)
  }
  if (incoming.url === app + 'api') return response.end('Report loaded')
  response.writeHead(404).end()
})

let gateway, browser, entry
try {
  const upstream = `http://${ip}:${await listen(backend)}`
  const reservation = createServer()
  const port = await listen(reservation)
  reservation.close()
  const key = join(directory, 'key.pem')
  const cert = execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:P-256',
    '-nodes', '-days', '1', '-keyout', key, '-subj', `/CN=${ip}`, '-addext', `subjectAltName=IP:${ip}`])
  entry = createSecureServer({ key: await readFile(key), cert }, (incoming, response) => {
    if (incoming.url === '/') return response.writeHead(200, { 'Content-Type': 'text/html' }).end('<main>Portal</main>')
    if (incoming.url !== control && !incoming.url.startsWith(app)) return response.writeHead(404).end()
    const proxy = request({ host: ip, port, path: incoming.url, method: incoming.method, headers: incoming.headers }, result => {
      result.pipe(response.writeHead(result.statusCode, result.headers))
    })
    proxy.on('error', () => response.writeHead(502).end())
    incoming.pipe(proxy)
  })
  const origin = `https://${ip}:${await listen(entry)}`
  await writeFile(join(directory, 'bonda.yaml'), `auth:
  url: ${upstream}/check
  credential: {type: header, name: X-Auth-Token}
session:
  allowedOrigins: [${origin}]
services:
  reports:
    host: ${ip}
    path: ${app}
    upstream: ${upstream}
    mode: auth_proxy
    identityHeader: X-Remote-User
`)
  gateway = spawn(resolve('bin/bonda'), ['-config', 'bonda.yaml', '-listen', `${ip}:${port}`], { cwd: directory })
  gateway.stderr.pipe(process.stderr)
  for (let attempt = 0; attempt < 100; attempt++) {
    if (await fetch(`http://${ip}:${port}/healthz`).then(result => result.ok).catch(() => false)) break
    await delay(50)
  }
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM })
  const page = await browser.newPage({ ignoreHTTPSErrors: true })
  page.setDefaultTimeout(5000)
  const urls = []
  page.on('request', incoming => urls.push(incoming.url()))
  await page.goto(origin)
  const rejected = await page.request.post(origin + control, {
    headers: { Origin: `https://${ip}:${port}`, 'X-Auth-Token': 'test' }
  })
  assert.equal(rejected.status(), 403)
  assert.equal((await page.request.get(origin + app)).status(), 401)
  const status = await page.evaluate(async path => {
    const result = await fetch(path, { method: 'POST', headers: { 'X-Auth-Token': 'test' } })
    return result.status
  }, control)
  assert.equal(status, 204)
  await page.evaluate(path => {
    const frame = document.createElement('iframe')
    frame.src = path
    document.body.append(frame)
  }, app)
  await page.frameLocator('iframe').getByText('Report loaded').waitFor()
  assert.deepEqual(urls, ['/', control, app, app + 'api'].map(path => origin + path))
  console.log('Shared IPv4 HTTPS entry passed: portal, session, iframe and API')
} finally {
  await browser?.close()
  gateway?.kill()
  entry?.close()
  backend.close()
  await rm(directory, { recursive: true, force: true })
}
