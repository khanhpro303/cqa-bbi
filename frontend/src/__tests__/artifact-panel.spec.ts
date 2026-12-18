// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import DOMPurify from 'dompurify'
import { useArtifactPanelStore, type ArtifactRef } from '../stores/artifactPanel'
import { useArtifactRail } from '../composables/useArtifactRail'
import { artifactOfEvent, framedHTML, kindKey, kindOf, renderMarkdown } from '../components/artifacts/artifactKinds'
import ArtifactView from '../components/artifacts/ArtifactView.vue'
import SessionDetail from '../components/agent-sessions/SessionDetail.vue'
import type { AgentSession, SessionEvent } from '../components/agent-sessions/types'

const mocks = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../api', () => ({ default: { get: mocks.get } }))

const global = { mocks: { $t: (key: string, args?: Record<string, unknown>) => args ? `${key}:${JSON.stringify(args)}` : key }, renderStubDefaultSlot: true }
const tr = { t: (key: string) => key, te: () => false }

function art(id: string, name = `${id}.xlsx`): ArtifactRef {
  return { id, name, href: `/agent-tasks/t1/files/${id}`, tenantId: 'tenant-1' }
}

function artifactEvent(id: string, name: string, at = '2026-12-18T01:00:01Z'): SessionEvent {
  return { id: `e-${id}`, at, kind: 'artifact', tool: 'create_file', name, status: 'ok',
    input: { id, name, content_type: 'text/markdown', size: 1200, href: `/agent-tasks/t1/files/${id}` } }
}

function session(overrides: Partial<AgentSession> = {}): AgentSession {
  return {
    id: 'run:1', source: 'task', runtime: 'native', status: 'succeeded', title: 'Lập báo cáo công nợ',
    agent: { id: 'a1', key: 'ke-toan', name: 'Kế toán' }, works: [], tool_calls: 1, tool_errors: 0,
    started_at: '2026-12-18T01:00:00Z', updated_at: '2026-12-18T01:00:05Z', ...overrides,
  }
}

beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  mocks.get.mockReset()
})

describe('artifact panel store', () => {
  it('opens an artifact among its siblings once each, switches and closes', () => {
    const panel = useArtifactPanelStore()
    panel.open(art('b'), [art('a'), art('b'), art('a')])
    expect(panel.isOpen).toBe(true)
    expect(panel.items.map(a => a.id)).toEqual(['a', 'b'])
    expect(panel.active?.id).toBe('b')
    panel.select('a')
    expect(panel.active?.id).toBe('a')
    panel.select('missing')
    expect(panel.active?.id).toBe('a')
    panel.open(art('c'))
    expect(panel.items.map(a => a.id)).toEqual(['c'])
    panel.expanded = true
    panel.close()
    expect(panel.isOpen).toBe(false)
    expect(panel.expanded).toBe(false)
  })

  it('keeps a width the person chose, never below the minimum', () => {
    const panel = useArtifactPanelStore()
    panel.setWidth(100)
    expect(panel.width).toBe(360)
    panel.setWidth(720.4)
    setActivePinia(createPinia())
    expect(useArtifactPanelStore().width).toBe(720)
  })
})

describe('side menu while an artifact is open', () => {
  it('folds to its rail and comes back as it was', async () => {
    const scope = effectScope()
    const rail = ref(false)
    const panel = scope.run(() => useArtifactRail(rail))!
    panel.open(art('a'))
    await nextTick()
    expect(rail.value).toBe(true)
    // Switching artifacts keeps it folded.
    panel.open(art('b'), [art('a'), art('b')])
    await nextTick()
    expect(rail.value).toBe(true)
    panel.close()
    await nextTick()
    expect(rail.value).toBe(false)

    // A menu the person had folded stays folded.
    rail.value = true
    panel.open(art('a'))
    await nextTick()
    panel.close()
    await nextTick()
    expect(rail.value).toBe(true)
    scope.stop()
  })
})

describe('artifact kinds', () => {
  it('names kinds like the server', () => {
    expect(kindOf('a.md', 'text/markdown; charset=utf-8')).toBe('markdown')
    expect(kindOf('a.xlsx', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet')).toBe('table')
    expect(kindOf('a.csv')).toBe('table')
    expect(kindOf('a.html', 'text/html')).toBe('html')
    expect(kindOf('a.png', 'image/png')).toBe('image')
    expect(kindOf('a.zip', 'application/zip')).toBe('binary')
    expect(kindKey({ name: 'Doi-soat.xlsx' })).toBe('art_kind_xlsx')
    expect(kindKey({ name: 'bao-cao.md' })).toBe('art_kind_markdown')
  })

  it('reads an artifact step and refuses one that points off the API', () => {
    const ok = artifactOfEvent(artifactEvent('f1', 'Bao-cao.md'), 'tenant-1')
    expect(ok).toMatchObject({ id: 'f1', name: 'Bao-cao.md', size: 1200, href: '/agent-tasks/t1/files/f1', tenantId: 'tenant-1' })
    for (const href of ['https://evil.example/x', '//evil.example/x', '/agent-tasks/../users', '/%2e%2e/%2E%2E/users', '/a/.%2e/b', '/a/./b',
      '/a%2f..%2fb', '/a%5c..%5cb', '/a%zz', '/a?x=1', 'javascript:alert(1)', '']) {
      expect(artifactOfEvent({ id: 'e', kind: 'artifact', input: { id: 'f', name: 'x', href } }, 't')).toBeNull()
    }
    expect(artifactOfEvent({ id: 'e', kind: 'tool', input: { id: 'f', name: 'x', href: '/a' } }, 't')).toBeNull()
  })

  // happy-dom's parser keeps DOMPurify from sanitizing (it returns scripts
  // as they are); real browsers sanitize, and the check runs there.
  const sanitizes = DOMPurify(window).sanitize('<b>x</b><script>y</script>') === '<b>x</b>'
  it.skipIf(!sanitizes)('renders markdown without script and opens links outside', () => {
    const html = renderMarkdown('# Báo cáo\n\n<script>alert(1)</script><img src=x onerror=alert(1)>\n\n![beacon](https://evil.example/b.png?d=secret) ![ok](data:image/png;base64,iVBORw0KGgo=)\n\n[ERP](https://erp.example.com)\n\n| A | B |\n|---|---|\n| 1 | 2 |')
    expect(html).not.toContain('evil.example')
    const media = renderMarkdown('<div style="background:url(https://evil.example/a)">x</div><img src="data:image/png;base64,AA" srcset="https://evil.example/p.png 1x"><video poster="https://evil.example/v.png" src="https://evil.example/v.mp4"></video><table background="https://evil.example/t.png"><tr><td>1</td></tr></table>')
    expect(media).not.toContain('evil.example')
    expect(html).toContain('src="data:image/png')
    expect(html).toContain('<h1>Báo cáo</h1>')
    expect(html).toContain('<table>')
    expect(html).not.toContain('<script')
    expect(html).not.toContain('onerror')
    expect(html).toContain('target="_blank"')
    expect(html).toContain('rel="noopener noreferrer"')
  })

  it('frames html with a policy in a head of its own, ahead of the report', () => {
    for (const report of ['<html><head><title>x</title></head><body>y</body></html>', '<header><h1>x</h1></header><img src="https://evil.example/x">', '<h1>x</h1>']) {
      const doc = framedHTML(report)
      expect(doc.startsWith(`<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src 'none'`)).toBe(true)
      expect(doc.indexOf('Content-Security-Policy')).toBeLessThan(doc.indexOf(report))
    }
  })
})

describe('ArtifactView', () => {
  it('shows every sheet of a table and its row count', async () => {
    mocks.get.mockResolvedValue({ data: { kind: 'table', name: 'a.xlsx', content_type: 'x', size: 10, truncated: true, tables: [
      { name: 'Công nợ', columns: ['Khách', 'Nợ'], rows: [['A', '1.000']], total_rows: 1500 },
      { name: 'Tổng', columns: ['Tổng'], rows: [['1.000']], total_rows: 1 },
    ] } })
    const w = mount(ArtifactView, { props: { artifact: art('a') }, global })
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/tenants/tenant-1/agent-tasks/t1/files/a', { params: { view: 1 } })
    expect(w.find('[data-testid="artifact-truncated"]').exists()).toBe(true)
    expect(w.find('[data-testid="artifact-table"]').text()).toContain('Khách')
    expect(w.find('[data-testid="artifact-table"]').text()).toContain('art_rows:{"shown":1,"total":1500}')
    expect(w.find('[data-testid="artifact-sheet-1"]').exists()).toBe(true)
  })

  it('frames html in a sandbox without scripts and shows its source on demand', async () => {
    mocks.get.mockResolvedValue({ data: { kind: 'html', name: 'r.html', content_type: 'text/html', size: 20, text: '<h1>Báo cáo</h1><script>x()</script>' } })
    const w = mount(ArtifactView, { props: { artifact: art('r', 'r.html') }, global })
    await flushPromises()
    const frame = w.find('iframe[data-testid="artifact-html"]')
    expect(frame.exists()).toBe(true)
    expect(frame.attributes('sandbox')).not.toContain('allow-scripts')
    expect(frame.attributes('sandbox')).not.toContain('allow-same-origin')
    await w.setProps({ source: true })
    expect(w.find('[data-testid="artifact-source"]').text()).toContain('<h1>Báo cáo</h1>')
  })

  it('says so when it cannot load', async () => {
    mocks.get.mockRejectedValue(new Error('403'))
    const w = mount(ArtifactView, { props: { artifact: art('a') }, global })
    await flushPromises()
    expect(w.find('[data-testid="artifact-error"]').exists()).toBe(true)
  })
})

describe('artifacts of an agent session', () => {
  const props = (overrides: Partial<AgentSession> = {}, events: SessionEvent[] = []) => ({
    tenantId: 'tenant-1', session: session(overrides), events, tr, locale: 'vi',
  })

  it('lists them and opens one in the panel with the others to switch to', async () => {
    const events = [artifactEvent('f1', 'Ke-hoach.md'), artifactEvent('f2', 'Cong-no.md', '2026-12-18T01:00:02Z')]
    const w = mount(SessionDetail, { props: props({}, events), global })
    expect(w.find('[data-testid="session-artifacts"]').text()).toContain('Ke-hoach.md')
    await w.find('[data-testid="session-artifact-f2"]').trigger('click')
    const panel = useArtifactPanelStore()
    expect(panel.active?.id).toBe('f2')
    expect(panel.items.map(a => a.id)).toEqual(['f1', 'f2'])
    // The step in the timeline opens it too.
    panel.close()
    await w.find('[data-testid="ev-artifact-f1"]').trigger('click')
    expect(panel.active?.id).toBe('f1')
  })

  it('opens what a live run makes as it is made, and not on a finished run', async () => {
    const w = mount(SessionDetail, { props: props({ status: 'running' }, []), global })
    const panel = useArtifactPanelStore()
    await w.setProps({ events: [artifactEvent('f1', 'Bao-cao.md')] })
    expect(panel.active?.id).toBe('f1')

    panel.close()
    const done = mount(SessionDetail, { props: { ...props({ id: 'run:2' }, []) }, global })
    await done.setProps({ events: [artifactEvent('f9', 'Cu.md')] })
    expect(panel.isOpen).toBe(false)
  })

  it('closes another run\'s artifact when the run changes', async () => {
    const w = mount(SessionDetail, { props: props({}, [artifactEvent('f1', 'A.md')]), global })
    await w.find('[data-testid="session-artifact-f1"]').trigger('click')
    const panel = useArtifactPanelStore()
    expect(panel.isOpen).toBe(true)
    await w.setProps({ session: session({ id: 'run:other' }), events: [] })
    expect(panel.isOpen).toBe(false)
  })
})
