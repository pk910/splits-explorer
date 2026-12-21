// Minimal Chrome DevTools Protocol driver (no dependencies).
import { spawn } from 'node:child_process'
import { mkdirSync } from 'node:fs'

export async function launch(profileDir, port = 9333) {
  mkdirSync(profileDir, { recursive: true })
  const proc = spawn('google-chrome', ['--headless=new', `--remote-debugging-port=${port}`, `--user-data-dir=${profileDir}`, '--no-first-run', '--disable-gpu', '--disk-cache-dir=' + profileDir + '/cache', 'about:blank'], { stdio: 'ignore' })
  let target
  for (let i = 0; i < 50; i++) {
    try { const list = await (await fetch(`http://127.0.0.1:${port}/json`)).json(); target = list.find((t) => t.type === 'page'); if (target) break } catch {}
    await new Promise((r) => setTimeout(r, 200))
  }
  if (!target) { proc.kill(); throw new Error('chrome did not start') }
  const ws = new WebSocket(target.webSocketDebuggerUrl)
  await new Promise((r) => (ws.onopen = r))
  let id = 0
  const pending = new Map()
  const listeners = []
  ws.onmessage = (e) => {
    const msg = JSON.parse(e.data)
    if (msg.id) { const p = pending.get(msg.id); pending.delete(msg.id); msg.error ? p.reject(new Error(msg.error.message)) : p.resolve(msg.result) }
    else listeners.forEach((l) => l(msg))
  }
  const send = (method, params = {}) => new Promise((resolve, reject) => { pending.set(++id, { resolve, reject }); ws.send(JSON.stringify({ id, method, params })) })
  const page = {
    send,
    on: (l) => listeners.push(l),
    async eval(expression) {
      const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text)
      return r.result.value
    },
    async goto(url) { await send('Page.navigate', { url }); },
    async waitFor(expression, ms = 20000) {
      const end = Date.now() + ms
      for (;;) {
        const v = await page.eval(expression).catch(() => undefined)
        if (v) return v
        if (Date.now() > end) throw new Error('timeout waiting for ' + expression)
        await new Promise((r) => setTimeout(r, 150))
      }
    },
    sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
    close() { ws.close(); proc.kill() },
  }
  await send('Page.enable'); await send('Runtime.enable'); await send('Network.enable')
  return page
}
