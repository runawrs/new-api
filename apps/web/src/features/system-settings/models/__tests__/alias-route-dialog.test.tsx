import { mock, test } from 'bun:test'
import assert from 'node:assert/strict'

import { resetSharedDomWindow } from '@/test-utils/happy-dom-env'

const { act } = await import('react')
const { createRoot } = await import('react-dom/client')
const { createInstance } = await import('i18next')
const { I18nextProvider, initReactI18next } = await import('react-i18next')
const { QueryClient, QueryClientProvider } = await import('@tanstack/react-query')
const { api } = await import('@/lib/api')

// The unrelated metadata tab imports the browser-only icon picker.
mock.module('../alias-basic-tab', () => ({ AliasBasicTab: () => null }))
const { AliasRouteDialog } = await import('../alias-route-dialog')

function button(label: string, scope: ParentNode = document) {
  const match = [...scope.querySelectorAll('button')].find(
    (element) => element.textContent?.trim() === label,
  )
  assert.ok(match, `Missing button: ${label}`)
  return match
}

test('pricing confirms locally and alias save closes before the options refresh', async () => {
  const i18n = createInstance()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    resources: { en: { translation: {} } },
  })
  const host = document.body.appendChild(document.createElement('div'))
  const root = createRoot(host)
  const client = new QueryClient()
  client.setQueryData(['system-options'], {
    success: true,
    data: [{ key: 'ModelRatio', value: '{"demo":1}' }],
  })

  const writes: string[] = []
  const closed: boolean[] = []
  let refreshes = 0
  let finishRefresh!: () => void
  const pendingRefresh = new Promise<void>((resolve) => {
    finishRefresh = resolve
  })
  const originalAdapter = api.defaults.adapter
  api.defaults.adapter = async (config) => {
    const url = config.url ?? ''
    let data: unknown = []
    if (config.method === 'put') {
      writes.push(url === '/api/option/' ? JSON.parse(config.data).key : url)
    } else if (url === '/api/option/') {
      refreshes++
      await pendingRefresh
    } else if (url === '/api/channel/alias_routes/demo') {
      data = { alias: 'demo', status: 1, layers: [], visible_groups: [] }
    } else if (url === '/api/channel' || url === '/api/vendors/') {
      data = { items: [] }
    }
    return {
      config,
      status: 200,
      statusText: 'OK',
      headers: {},
      data: { success: true, data },
    }
  }

  try {
    await act(async () => {
      root.render(
        <QueryClientProvider client={client}>
          <I18nextProvider i18n={i18n}>
            <AliasRouteDialog
              open
              alias='demo'
              onOpenChange={(open) => closed.push(open)}
              onSaved={() => {}}
            />
          </I18nextProvider>
        </QueryClientProvider>,
      )
    })
    await act(async () => button('Mapping').click())
    await act(async () => button('Pricing').click())
    const input = document.querySelector<HTMLInputElement>(
      'input[inputmode="decimal"]',
    )
    assert.ok(input)
    const editor = input.closest('[data-slot="dialog-content"]')
    assert.ok(editor)
    await act(async () => {
      const setValue = Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        'value',
      )?.set
      assert.ok(setValue)
      setValue.call(input, '8')
      input.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await act(async () => button('Save', editor).click())
    assert.equal(input.isConnected, false)
    assert.deepEqual(writes, [])
    assert.deepEqual(closed, [])

    await act(async () => button('Save').click())
    assert.deepEqual(writes, [
      '/api/channel/alias_routes/demo',
      '/api/channel/alias_routes/demo/meta',
      'ModelRatio',
    ])
    assert.equal(refreshes, 1)
    assert.deepEqual(closed, [false])
  } finally {
    finishRefresh()
    await act(async () => root.unmount())
    api.defaults.adapter = originalAdapter
    client.clear()
    await resetSharedDomWindow()
  }
})
