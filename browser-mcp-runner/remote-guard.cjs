// Playwright MCP loads this file with --init-page before a task uses a remote
// browser. It lets that browser open pages only on the task's websites. Page
// interception (--allowed-origins) misses redirects, so the guard listens on
// the browser itself: that covers redirects, popups and frames. A page may
// still load its own scripts, styles and images from other websites.
const installed = new WeakMap()

function allowed(raw, origins) {
  try {
    const url = new URL(raw)
    if (['about:', 'blob:', 'data:'].includes(url.protocol)) return true
    return ['http:', 'https:'].includes(url.protocol) && origins.has(url.origin)
  } catch {
    return false
  }
}

async function install(browser) {
  const origins = new Set(JSON.parse(process.env.BROWSER_MCP_REMOTE_ORIGINS))
  const session = await browser.newBrowserCDPSession()
  session.on('Fetch.requestPaused', ({ requestId, request }) => {
    const reply = allowed(request.url, origins)
      ? session.send('Fetch.continueRequest', { requestId })
      : session.send('Fetch.failRequest', { requestId, errorReason: 'BlockedByClient' })
    // The page can close before the reply. The request ends with it.
    reply.catch(() => {})
  })
  await session.send('Fetch.enable', { patterns: [{ resourceType: 'Document', requestStage: 'Request' }] })
  // Some vendors close a browser that gets no command for a while. A task may
  // wait for a person much longer than that.
  const every = Number(process.env.BROWSER_MCP_REMOTE_KEEP_ALIVE_MS)
  if (!every) return
  const timer = setInterval(() => session.send('Browser.getVersion').catch(() => {}), every)
  timer.unref()
  browser.once('disconnected', () => clearInterval(timer))
}

// A failure here fails the tool call, so no page opens without the guard.
exports.default = async ({ page }) => {
  const browser = page.context().browser()
  if (!installed.has(browser)) installed.set(browser, install(browser))
  await installed.get(browser)
  // A service worker, for example from a saved sign-in, could open its website
  // without a request that the guard sees.
  const tab = await page.context().newCDPSession(page)
  await tab.send('Network.enable')
  await tab.send('Network.setBypassServiceWorker', { bypass: true })
}
