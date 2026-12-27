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
import { useEffect, useRef, useState, lazy, Suspense } from 'react'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

const Artwork = lazy(() => import('./artwork'))
const base = '/api/user/annual-recap/'

type Status = {
  visible: boolean
  auto?: boolean
  retryAfter?: number
}

function Eligibility({ uid }: { uid: number }) {
  const [visible, show] = useState(false)
  const automatic = useRef(false)
  useEffect(() => {
    let ended = false
    let busy = false
    let timer: ReturnType<typeof setTimeout>
    const current = () =>
      !ended && useAuthStore.getState().auth.user?.id === uid
    const check = async () => {
      if (!current() || busy) return
      clearTimeout(timer)
      busy = true
      try {
        const res = await api.get(base + 'status', {
          skipBusinessError: true,
          disableDuplicate: true,
          skipErrorHandler: true,
        })
        if (!current()) return
        const status: Status = res.data.success && res.data.data
        if (!status?.visible) {
          show(false)
          if (status?.retryAfter)
            timer = setTimeout(check, status.retryAfter * 1000)
          return
        }
        if (status.auto) {
          const seen = await api.post(
            base + 'seen',
            {},
            {
              skipBusinessError: true,
              disableDuplicate: true,
              skipErrorHandler: true,
            },
          )
          if (!current()) return
          automatic.current = !!seen.data.data?.show
        }
        show(true)
      } catch {
        if (current()) timer = setTimeout(check, 60000)
      } finally {
        busy = false
      }
    }
    const focus = () => {
      if (!document.hidden) void check()
    }
    void check()
    document.addEventListener('visibilitychange', focus)
    return () => {
      ended = true
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', focus)
    }
  }, [uid])
  return visible ? (
    <Suspense fallback={null}>
      <Artwork uid={uid} auto={automatic.current} />
    </Suspense>
  ) : null
}

export function AnnualRecap() {
  const uid = useAuthStore((s) => s.auth.user?.id)
  return uid ? <Eligibility key={uid} uid={uid} /> : null
}
