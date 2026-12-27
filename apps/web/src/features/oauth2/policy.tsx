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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { formatQuota } from '@/lib/format'
import { api } from '@/lib/api'
import { toast } from 'sonner'

export type Grant = {
  kind: 'oauth'
  id: number
  grant_id: number
  version: number
  name: string
  client_id: string
  groups: string[]
  pending: string[]
  models: string[]
  model_limits_enabled: boolean
  allow_ips: string | null
  setting: string
  expired_time: number
  status: number
  quota_version: number
  unlimited_quota: boolean
  remain_quota_display: number
  used_quota_display: number
}

type Options = Record<string, string[]>
export type GrantDetail = Grant & { options: Options }

export function GrantSummary({ grant }: { grant: Grant }) {
  const { t } = useTranslation()
  const expired = grant.expired_time !== -1 && grant.expired_time <= Date.now() / 1000
  return <div className='text-muted-foreground space-y-1 text-xs break-words'>
    <p>{t('Allowed groups')} · {grant.groups.join(', ') || t('None')}</p>
    {grant.pending.length > 0 && <p>{t('Awaiting collection')} · {grant.pending.join(', ')}</p>}
    <p>{t('Models')} · {grant.model_limits_enabled ? grant.models.join(', ') || t('None') : t('All')}</p>
    <p>{t('Used')} {formatQuota(grant.used_quota_display)} · {t('Remaining')} {grant.unlimited_quota ? t('Unlimited') : formatQuota(grant.remain_quota_display)}</p>
    <p>{t('Expires')} · {grant.expired_time < 0 ? t('Never') : new Date(grant.expired_time * 1000).toLocaleString()}</p>
    {grant.allow_ips && <p>{t('IP Restriction')} · {grant.allow_ips}</p>}
    {expired && <strong>{t('Expired')}</strong>}
    {grant.status !== 1 && <strong>{t('Disabled')}</strong>}
  </div>
}

function toggle(values: string[], value: string) {
  return values.includes(value) ? values.filter((x) => x !== value) : [...values, value]
}

function localDate(expiry?: number) {
  if (!expiry || expiry < 0) return ''
  const date = new Date(expiry * 1000)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0, 19)
}

export function PolicyForm(props: {
  grant?: Grant
  options: Options
  busy: boolean
  save: (policy: Record<string, unknown>) => void
}) {
  const { t } = useTranslation()
  const g = props.grant
  const [groups, setGroups] = useState(g?.groups ?? [])
  const [limited, setLimited] = useState(g?.model_limits_enabled ?? true)
  const [models, setModels] = useState(g?.models ?? [])
  const [unlimited, setUnlimited] = useState(g?.unlimited_quota ?? false)
  const [amount, setAmount] = useState(g?.unlimited_quota ? '' : String(g?.remain_quota_display ?? ''))
  const [expiry, setExpiry] = useState(localDate(g?.expired_time))
  const [ips, setIps] = useState(g?.allow_ips ?? '')
  const [setting, setSetting] = useState(g?.setting ?? '')
  const names = [...new Set([...Object.keys(props.options), ...groups])]
  const choices = [...new Set([...groups.flatMap((x) => Object.hasOwn(props.options, x) ? props.options[x] : []), ...models])]
  const removed = g?.groups.filter((x) => !groups.includes(x)) ?? []
  const added = groups.filter((x) => !g?.groups.includes(x))

  function submit() {
    if (g && !window.confirm(t('Apply these permissions to the application?') +
      '\n+ ' + added.join(', ') + '\n− ' + removed.join(', '))) return
    const policy: Record<string, unknown> = {
      model_limits_enabled: limited, models, allow_ips: ips, setting,
    }
    if (!g || added.length || removed.length) policy.groups = groups
    if (!g || expiry !== localDate(g.expired_time)) {
      policy.expired_time = expiry ? Math.floor(new Date(expiry).getTime() / 1000) : -1
    }
    if (!g || unlimited !== g.unlimited_quota || (!unlimited && Number(amount) !== g.remain_quota_display)) {
      policy.unlimited_quota = unlimited
      if (g) policy.quota_version = g.quota_version
      if (!unlimited) policy.remain_quota_display = Number(amount)
    }
    props.save(policy)
  }

  return <form className='space-y-4 text-sm' onSubmit={(e) => { e.preventDefault(); submit() }}>
    <fieldset className='space-y-2'>
      <legend className='font-medium'>{t('Allowed groups')}</legend>
      <div className='flex flex-wrap gap-3'>
        {names.map((name) => <label key={name} className='flex items-center gap-1.5'>
          <input type='checkbox' checked={groups.includes(name)} onChange={() => setGroups(toggle(groups, name))} />
          {name}
        </label>)}
      </div>
      {!groups.length && <p className='text-muted-foreground'>{t('No groups means no API access.')}</p>}
    </fieldset>
    <label className='flex gap-2'>
      <input type='checkbox' checked={limited} onChange={() => setLimited(!limited)} />
      {t('Limit models')}
    </label>
    {limited && <div className='max-h-40 space-y-1 overflow-y-auto rounded-md border p-3'>
      {choices.map((name) => <label key={name} className='flex items-center gap-2 break-all'>
        <input type='checkbox' checked={models.includes(name)} onChange={() => setModels(toggle(models, name))} />{name}
      </label>)}
      {!models.length && <p>{t('No selected model can be called.')}</p>}
    </div>}
    <label className='flex gap-2'>
      <input type='checkbox' checked={unlimited} onChange={() => setUnlimited(!unlimited)} />
      {t('Unlimited quota')}
    </label>
    {!unlimited && <label className='grid gap-1'>{t('Shared remaining quota')} · {formatQuota(1)}
      <Input type='number' step='any' min={g ? '0' : '0.00000001'} required value={amount} onChange={(e) => setAmount(e.target.value)} />
    </label>}
    <label className='grid gap-1'>{t('Expires')} · {t('Leave blank for no expiry')}
      <Input type='datetime-local' step='1' value={expiry} onChange={(e) => setExpiry(e.target.value)} />
    </label>
    <label className='grid gap-1'>{t('IP restrictions, one per line')}
      <textarea className='rounded-md border p-2' value={ips} onChange={(e) => setIps(e.target.value)} />
    </label>
    <details>
      <summary>{t('Advanced settings')}</summary>
      <label className='mt-2 grid gap-1'>{t('Relay settings (JSON)')}
        <textarea className='rounded-md border p-2 font-mono' value={setting} onChange={(e) => setSetting(e.target.value)} />
      </label>
    </details>
    <Button type='submit' disabled={props.busy || (!g && (!groups.length || (limited && !models.length)))}>
      {g ? t('Save') : t('Allow API access')}
    </Button>
  </form>
}

export function GrantRow(props: { grant: Grant; refresh: () => void }) {
  const { t } = useTranslation()
  const [detail, setDetail] = useState<GrantDetail>()
  const [busy, setBusy] = useState(false)
  const g = props.grant
  const base = '/api/user/oauth-grants/' + g.grant_id
  async function update(action: 'edit' | 'save' | 'revoke' | 'reissue' | 'toggle', policy?: Record<string, unknown>, group?: string) {
    if (action === 'revoke' && !window.confirm(t('Disconnect this application and revoke all its keys?'))) return
    if (action === 'reissue' && !window.confirm(t('Invalidate the current group key immediately?') + ' ' + group)) return
    setBusy(true)
    try {
      if (action === 'edit') {
        const res = await api.get(base)
        setDetail(res.data.data)
        return
      }
      const version = detail?.version ?? g.version
      if (action === 'save' || action === 'toggle') {
        await api.patch(base, { version, policy: policy ?? { enabled: g.status !== 1 } })
      } else {
        await api.post(base + '/' + action, { version, group })
      }
      setDetail(undefined)
      props.refresh()
    } catch {
      toast.error(t('Could not save. Check permissions and refresh the balance.'))
    } finally {
      setBusy(false)
    }
  }
  return <li data-api-key-id={g.id} className='space-y-3 p-3'>
    <div className='flex flex-wrap items-center justify-between gap-2'>
      <div className='min-w-0 text-sm font-semibold break-words'>{g.name} · OAuth</div>
      <div className='flex flex-wrap gap-2'>
        <Button size='sm' variant='outline' disabled={busy} onClick={() => detail ? setDetail(undefined) : void update('edit')}>{detail ? t('Cancel') : t('Edit')}</Button>
        <Button size='sm' variant='outline' disabled={busy} onClick={() => void update('toggle')}>{g.status === 1 ? t('Disable') : t('Enable')}</Button>
        <Button size='sm' variant='destructive' disabled={busy} onClick={() => void update('revoke')}>{t('Revoke')}</Button>
      </div>
    </div>
    <GrantSummary grant={detail ?? g} />
    {detail && <div className='max-w-2xl space-y-3 rounded-lg border p-4'>
      <PolicyForm grant={detail} options={detail.options} busy={busy} save={(p) => void update('save', p)} />
      {detail.groups.filter((x) => !detail.pending.includes(x)).map((x) =>
        <Button key={x} className='me-2' variant='outline' size='sm' disabled={busy} onClick={() => void update('reissue', undefined, x)}>{t('Reissue')} · {x}</Button>)}
    </div>}
  </li>
}
