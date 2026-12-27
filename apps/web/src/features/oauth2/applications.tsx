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
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { api } from '@/lib/api'

type Client = {
  name: string
  client_id: string
  version: number
  redirect_uris: string
  enabled: boolean
  allow_keys: boolean
}
const blank: Client = { name: '', client_id: '', version: 0, redirect_uris: '', enabled: true, allow_keys: false }
const clients = '/api/oauth2/clients'
const grants = '/api/user/oauth-grants'

export function OAuthApplications() {
  const { t } = useTranslation()
  const [list, setList] = useState<Client[]>()
  const [edit, setEdit] = useState<Client>(blank)
  const [secret, setSecret] = useState('')
  const [busy, setBusy] = useState(false)
  const load = useCallback(async () => {
    try {
      const res = await api.get(clients, { skipErrorHandler: true })
      setList(res.data.data)
    } catch { setList(undefined) }
  }, [])
  useEffect(() => { void load() }, [load])

  async function save() {
    setBusy(true)
    try {
      if (edit.client_id) {
        await api.patch(clients + '/' + edit.client_id, edit)
      } else {
        const result = await api.post(clients, edit)
        setSecret(result.data.data.client_id + '\n' + result.data.data.client_secret)
      }
      setEdit(blank)
      await load()
    } catch {
      toast.error(t('Check the registered HTTPS callback and try again.'))
    } finally {
      setBusy(false)
    }
  }

  if (!list) return null
  return <section className='space-y-4 rounded-xl border p-4 text-sm'>
    <h2 className='font-semibold'>{t('Applications using New API sign-in')}</h2>
    {list.map((item) => <div className='flex items-center justify-between gap-3' key={item.client_id}>
      <div className='min-w-0 break-all'>
        {item.name} · {item.enabled ? t('Enabled') : t('Disabled')}
        <p className='text-muted-foreground text-xs'>{item.client_id}</p>
      </div>
      <Button type='button' variant='outline' onClick={() => setEdit(item)}>{t('Edit')}</Button>
    </div>)}
    {secret && <div className='space-y-2 rounded-md border p-3'>
      <p>{t('Save the client ID and secret now. The secret is shown once.')}</p>
      <pre className='text-xs break-all whitespace-pre-wrap'>{secret}</pre>
      <Button type='button' onClick={() => setSecret('')}>{t('Close')}</Button>
    </div>}
    <form className='grid max-w-xl gap-3' onSubmit={(e) => { e.preventDefault(); void save() }}>
      <label className='grid gap-1'>{t('Application name')}
        <Input required value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} />
      </label>
      <label className='grid gap-1'>{t('HTTPS callback URLs, one per line')}
        <textarea required className='rounded-md border p-2' value={edit.redirect_uris} onChange={(e) => setEdit({ ...edit, redirect_uris: e.target.value })} />
      </label>
      <label className='flex gap-2'><input type='checkbox' checked={edit.enabled} onChange={() => setEdit({ ...edit, enabled: !edit.enabled })} />{t('Enabled')}</label>
      <label className='flex gap-2'><input type='checkbox' checked={edit.allow_keys} onChange={() => setEdit({ ...edit, allow_keys: !edit.allow_keys })} />{t('Allow requests for group keys')}</label>
      <div className='flex gap-2'>
        <Button type='submit' disabled={busy || !!secret}>{edit.client_id ? t('Save') : t('Register application')}</Button>
        {edit.client_id && <Button type='button' variant='outline' onClick={() => setEdit(blank)}>{t('Cancel')}</Button>}
      </div>
    </form>
  </section>
}

type Connection = Pick<Client, 'name' | 'client_id' | 'version'> & { grant_id: number; keys: boolean }

export function ConnectedApplications() {
  const { t } = useTranslation()
  const [list, setList] = useState<Connection[]>([])
  useEffect(() => {
    api.get(grants, { skipErrorHandler: true }).then((r) => setList(r.data.data ?? [])).catch(() => setList([]))
  }, [])
  async function revoke(item: Connection) {
    if (!window.confirm(t('Disconnect this application and revoke all its keys?'))) return
    try {
      await api.post(grants + '/' + item.grant_id + '/revoke', { version: item.version })
      setList((items) => items.filter((x) => x.grant_id !== item.grant_id))
    } catch {
      toast.error(t('Could not save. Check permissions and refresh the balance.'))
    }
  }
  if (!list.length) return null
  return <section className='space-y-4 rounded-xl border p-4'>
    <h2 className='font-semibold'>{t('Connected applications')}</h2>
    {list.map((item) => <div className='flex items-center justify-between gap-2 text-sm' key={item.grant_id}>
      <div className='min-w-0 break-all'>{item.name} · {item.keys ? t('Keys') : t('Sign in only')}
        <p className='text-muted-foreground text-xs'>{item.client_id}</p>
      </div>
      <Button variant='outline' size='sm' onClick={() => void revoke(item)}>{t('Revoke')}</Button>
    </div>)}
  </section>
}
