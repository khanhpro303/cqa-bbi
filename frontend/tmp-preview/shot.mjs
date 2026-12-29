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
const g = edited.data.find(p => p.key === 'tool_rules_debt'); g.value = 'Khi chưa rõ công nợ hay tiền của một đơn thì hỏi lại một câu.'; g.customized = true
g.changed_base = g.default.replace('hỏi đúng một câu', 'hỏi lại').replace('- {he_thong_hoi}\n', '')
const reader = structuredClone(edited); reader.can_write = false
mkdirSync('shots', { recursive: true })
const browser = await chromium.launch()
const problems = []
async function open(name, width, height, data, query = '') {
  const page = await browser.newPage({ viewport: { width, height }, deviceScaleFactor: 1 })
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
  await page.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-1-danh-sach.jpg` })
  await page.click('[data-testid="task-prompt-group-bot_tools"] .v-expansion-panel-title')
  await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-tools-orders"]')
  await page.waitForTimeout(300)
  await page.locator('[data-testid="task-prompt-group-bot_tools"]').scrollIntoViewIfNeeded()
  await page.locator('[data-testid="task-prompt-group-bot_tools"]').screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-2-nhom-cong-cu.jpg` })
  await page.click('[data-testid="task-prompt-tool_lookup_order"]')
  await page.waitForSelector('[data-testid="task-prompt-tool-parts"]'); await page.waitForTimeout(500)
  await page.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-3-sua-loi-dan.jpg` })
  await page.locator('.v-dialog .v-card-text').evaluate(el => el.scrollTo(0, el.scrollHeight)); await page.waitForTimeout(300)
  await page.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-4-bot-se-doc.jpg` })
  const over = await page.locator('.v-dialog .v-card-text').evaluate(el => el.scrollWidth - el.clientWidth)
  if (over > 0) problems.push(`${tag}: hộp sửa tràn ngang ${over}px`)
  await page.locator('.v-dialog button:has-text("Hủy"), .v-dialog button:has-text("Huỷ")').last().click(); await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-changed-only"]'); await page.waitForTimeout(500)
  await page.click('[data-testid="task-prompt-chatbot_delivery_tool"]'); await page.waitForSelector('[data-testid="changed-default"]'); await page.waitForTimeout(500)
  await page.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-5-ban-goc-moi.jpg` })
  await page.close()
}
for (const [tag, w, h, q] of [['may-tinh', 1280, 900, ''], ['nen-toi', 1280, 900, '?dark=1'], ['dien-thoai', 390, 844, '']]) {
  const r = await open(tag, w, h, edited, q)
  await r.click('[data-testid="task-prompt-group-bot_tools"] .v-expansion-panel-title'); await r.waitForTimeout(500)
  await r.click('[data-testid="task-prompt-tools-debt"]'); await r.waitForTimeout(300)
  await r.locator('[data-testid="task-prompt-tools-debt"]').evaluate(el => el.scrollIntoView({ block: 'center' })); await r.waitForTimeout(200)
  await r.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-1-nhom.jpg` })
  await r.click('[data-testid="task-prompt-tool_rules_debt"]'); await r.waitForSelector('[data-testid="changed-default"]'); await r.waitForTimeout(500)
  await r.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-2-ban-moi.jpg` })
  await r.locator('.v-dialog button:has-text("Hủy"), .v-dialog button:has-text("Huỷ")').last().click(); await r.waitForTimeout(500)
  await r.locator('[data-testid="task-prompt-search"] input').fill('Lên đơn qua chatbot'); await r.waitForTimeout(600)
  await r.locator('[data-testid="task-prompt-chatbot_order_cart"]').first().click(); await r.waitForSelector('[data-testid="task-prompt-fixed-rules"]'); await r.waitForTimeout(400)
  await r.locator('[data-testid="task-prompt-fixed-rules"]').scrollIntoViewIfNeeded(); await r.waitForTimeout(300)
  const over = await r.locator('.v-dialog .v-card-text').evaluate(el => el.scrollWidth - el.clientWidth)
  if (over > 0) problems.push(`${tag}: hộp sửa tràn ngang ${over}px`)
  await r.screenshot({ type: 'jpeg', quality: 62, path: `shots/${tag}-3-phan-co-dinh.jpg` })
  await r.close()
}
await browser.close()
console.log(JSON.stringify(problems, null, 1))
