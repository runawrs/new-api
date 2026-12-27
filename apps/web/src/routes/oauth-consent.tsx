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
import { createFileRoute, redirect } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'
import { Button } from '@/components/ui/button'
import { GrantSummary, PolicyForm, type Grant } from '@/features/oauth2/policy'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute('/oauth-consent')({
  validateSearch: z.object({ request: z.string().regex(/^[A-Za-z0-9_-]{43}$/) }),
  beforeLoad: ({ location }) => {
    const { auth } = useAuthStore.getState()
    if (!auth.user || !auth.accessToken) throw redirect({ to: '/sign-in', search: { redirect: location.href } })
  },
  component: Consent,
})

type Preview = {
  ticket: string
  client_id: string
  name: string
  callback: string
  username: string
  keys: boolean
  options?: Record<string, string[]>
  existing?: Grant
}

function Consent() {
  const { request } = Route.useSearch()
  const { t } = useTranslation()
  const [preview, setPreview] = useState<Preview>()
  const [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (window.top !== window.self) {
      setFailed(true)
      return
    }
    const controller = new AbortController()
    setPreview(undefined)
    setFailed(false)
    api.post('/api/oauth2/consent/preview', { request }, { signal: controller.signal })
      .then((r) => {
        if (!controller.signal.aborted) setPreview(r.data.data)
      })
      .catch(() => { if (!controller.signal.aborted) setFailed(true) })
    return () => controller.abort()
  }, [request])

  async function decide(decision: string, policy?: Record<string, unknown>) {
    if (!preview || busy) return
    setBusy(true)
    try {
      const result = await api.post('/api/oauth2/consent', { request, ticket: preview.ticket, decision, policy })
      const target = new URL(result.data.data.redirect)
      if (target.protocol !== 'https:' || target.origin + target.pathname !== new URL(preview.callback).origin + new URL(preview.callback).pathname) throw new Error()
      window.location.replace(target.href)
    } catch {
      setFailed(true)
      setBusy(false)
    }
  }

  return <main className='bg-muted/40 min-h-svh px-4 py-10'>
    <section className='bg-card mx-auto max-w-lg space-y-5 rounded-xl border p-6 shadow-sm'>
      <p className='text-muted-foreground text-sm'>New API · OpenID Connect</p>
      {failed && <p role='alert'>{t('Authorization failed. Restart from the application.')}</p>}
      {!failed && !preview && <p role='status'>{t('Loading...')}</p>}
      {!failed && preview && <>
        <h1 className='text-xl font-semibold break-words'>{preview.name}</h1>
        <div className='space-y-1 text-sm break-all'>
          <p>{t('Account')} · {preview.username}</p>
          <p>{t('Return to')} · {new URL(preview.callback).host}</p>
          <p className='text-muted-foreground text-xs'>{preview.client_id}</p>
        </div>
        <p className='text-sm'>{t('This app will receive a unique account identifier.')}</p>
        {preview.existing && <>
          <p className='text-sm'>{t('Signing in alone leaves previous API access unchanged.')}</p>
          <GrantSummary grant={preview.existing} />
        </>}
        {preview.keys && <p className='rounded-md border p-3 text-sm'>{t('API calls spend your shared quota. Manage or revoke access in Keys.')}</p>}
        {preview.keys && !preview.existing && <PolicyForm options={preview.options ?? {}} busy={busy} save={(p) => void decide('keys', p)} />}
        {preview.keys && preview.existing && <Button disabled={busy} onClick={() => void decide('keys')}>{t('Keep current permissions')}</Button>}
        <div className='flex flex-wrap gap-2 border-t pt-4'>
          <Button disabled={busy} variant={preview.keys ? 'outline' : 'default'} onClick={() => void decide('login')}>{t('Sign in only')}</Button>
          <Button disabled={busy} variant='ghost' onClick={() => void decide('deny')}>{t('Deny')}</Button>
        </div>
      </>}
    </section>
  </main>
}
