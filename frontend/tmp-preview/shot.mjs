import { chromium } from 'playwright'
import { readFileSync, mkdirSync } from 'node:fs'
const base = JSON.parse(readFileSync(new URL('./prompts.json', import.meta.url)))
const edited = structuredClone(base)
const d = edited.data.find(p => p.key === 'chatbot_delivery_tool')
d.value = 'Tra đơn đã lên bảng kê giao hàng.\nKhông thấy đơn thì tra thêm vận đơn trước khi trả lời.'
d.customized = true
const lines = d.default.split('\n'); lines[1] = 'Mỗi dòng kết quả là một phiếu xuất (câu của bản gốc cũ, dữ liệu mẫu).'
d.changed_base = lines.join('\n')
const o = edited.data.find(p => p.key === 'tool_lookup_order'); o.value = o.value + ' Trả lời ngắn, nêu mã đơn trước.'; o.customized = true
mkdirSync('shots', { recursive: true })
const browser = await chromium.launch()
const problems = []
async function open(name, width, height, data, query = '') {
  const page = await browser.newPage({ viewport: { width, height }, deviceScaleFactor: width < 500 ? 2 : 1 })
  page.on('pageerror', e => problems.push(`${name}: ${e.message}`))
  page.on('console', m => { if (m.type() === 'error') problems.push(`${name}: ${m.text()}`) })
  await page.route('**/api/v1/**', r => {
    const url = r.request().url()
    if (url.endsWith('/settings/ai-prompts')) return r.fulfill({ json: data })
    return r.fulfill({ json: { prompt: 'xem trước' } })
  })
  await page.goto(`http://localhost:4173/tmp-preview/index.html${query}`)
  await page.waitForSelector('[data-testid="task-prompt-group-bot_tools"]')
  await page.waitForTimeout(600)
  const wide = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  if (wide > 0) problems.push(`${name}: tràn ngang ${wide}px`)
  return page
}
async function tour(tag, width, height, query) {
  const page = await open(tag, width, height, edited, query)
  await page.screenshot({ path: `shots/${tag}-1-danh-sach.png` })
  await page.click('[data-testid="task-prompt-group-bot_tools"] .v-expansion-panel-title')
  await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-tools-orders"]')
  await page.waitForTimeout(300)
  await page.locator('[data-testid="task-prompt-group-bot_tools"]').scrollIntoViewIfNeeded()
  await page.locator('[data-testid="task-prompt-group-bot_tools"]').screenshot({ path: `shots/${tag}-2-nhom-cong-cu.png` })
  await page.click('[data-testid="task-prompt-tool_lookup_order"]')
  await page.waitForSelector('[data-testid="task-prompt-tool-parts"]'); await page.waitForTimeout(500)
  await page.screenshot({ path: `shots/${tag}-3-sua-loi-dan.png` })
  await page.locator('.v-dialog .v-card-text').evaluate(el => el.scrollTo(0, el.scrollHeight)); await page.waitForTimeout(300)
  await page.screenshot({ path: `shots/${tag}-4-bot-se-doc.png` })
  const over = await page.locator('.v-dialog .v-card-text').evaluate(el => el.scrollWidth - el.clientWidth)
  if (over > 0) problems.push(`${tag}: hộp sửa tràn ngang ${over}px`)
  await page.locator('.v-dialog button:has-text("Hủy"), .v-dialog button:has-text("Huỷ")').last().click(); await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-changed-only"]'); await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-chatbot_delivery_tool"]'); await page.waitForSelector('[data-testid="changed-default"]'); await page.waitForTimeout(500)
  await page.screenshot({ path: `shots/${tag}-5-ban-goc-moi.png` })
  await page.close()
}
await tour('may-tinh', 1280, 900, '')
await tour('nen-toi', 1280, 900, '?dark=1')
await tour('dien-thoai', 390, 844, '')
const s = await open('tim', 390, 844, base)
await s.locator('[data-testid="task-prompt-search"] input').fill('sepay'); await s.waitForTimeout(600)
await s.screenshot({ path: 'shots/dien-thoai-6-tim-sepay.png', fullPage: true })
await browser.close()
console.log(JSON.stringify(problems, null, 1))
