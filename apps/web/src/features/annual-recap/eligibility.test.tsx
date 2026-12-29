/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { afterAll, test, expect } from 'bun:test'
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'
import { resetSharedDomWindow } from '@/test-utils/happy-dom-env'
import { AnnualRecap } from './index'
import { inviteURL } from './artwork'

afterAll(resetSharedDomWindow)

test('a stale eligibility response cannot open a report after switching accounts', async () => {
  const initial = useAuthStore.getState().auth
  const adapter = api.defaults.adapter
  const container = document.createElement('div')
  const root = createRoot(container)
  const requests: string[] = []
  let release!: () => void
  const pending = new Promise<void>((resolve) => {
    release = resolve
  })
  api.defaults.adapter = async (config) => {
    requests.push(config.url!)
    const first = requests.length === 1
    if (first) await pending
    return {
      config,
      status: 200,
      statusText: 'OK',
      headers: {},
      data: { success: true, data: { visible: first, auto: first } },
    }
  }
  try {
    initial.setUser({ id: 1, username: 'before', role: 1 })
    await act(async () => root.render(<AnnualRecap />))
    await act(async () =>
      initial.setUser({ id: 2, username: 'after', role: 1 }),
    )
    await act(async () => release())
    expect(requests).toEqual([
      '/api/user/annual-recap/status',
      '/api/user/annual-recap/status',
    ])
    expect(container.childElementCount).toBe(0)
  } finally {
    await act(async () => root.unmount())
    api.defaults.adapter = adapter
    initial.setUser(initial.user)
  }
})

test('poster QR uses the canonical signup URL and preserves the exact invite code', () => {
  expect(inviteURL('aB12')).toBe('https://castorice.shop/sign-up?aff=aB12')
  const url = new URL(inviteURL('aB+9&test=1'))
  expect([...url.searchParams]).toEqual([['aff', 'aB+9&test=1']])
})
