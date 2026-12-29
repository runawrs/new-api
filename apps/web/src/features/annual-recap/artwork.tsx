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
import Claude from '@lobehub/icons/es/Claude/components/Color'
import DeepSeek from '@lobehub/icons/es/DeepSeek/components/Color'
import Gemini from '@lobehub/icons/es/Gemini/components/Color'
import OpenAI from '@lobehub/icons/es/OpenAI/components/Mono'
import { QRCodeSVG } from 'qrcode.react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { api, getSelf } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { dock, modal, style } from './art'

const base = '/api/user/annual-recap/'
const icons = {
  gemini: Gemini,
  claude: Claude,
  deepseek: DeepSeek,
  openai: OpenAI,
}

export function inviteURL(code: string) {
  return 'https://castorice.shop/sign-up?aff=' + encodeURIComponent(code)
}

type Invite = {
  target: HTMLIFrameElement
  code: string
  nickname: string
}

export default function Artwork({ uid, auto }: { uid: number; auto: boolean }) {
  const { t } = useTranslation()
  const [invite, setInvite] = useState<Invite>()
  const qr = useRef<SVGSVGElement>(null)
  useEffect(() => {
    if (
      !invite ||
      !qr.current ||
      !invite.target.isConnected ||
      useAuthStore.getState().auth.user?.id !== uid
    )
      return
    invite.target.contentWindow?.postMessage(
      {
        type: 'annual:invite',
        code: invite.code,
        nickname: invite.nickname,
        qr: new XMLSerializer().serializeToString(qr.current),
      },
      '*'
    )
  }, [invite, uid])
  const slot = useRef<HTMLSpanElement>(null)
  const icon = useRef<HTMLSpanElement>(null)
  useEffect(() => {
    let ended = false
    const current = () =>
      !ended && useAuthStore.getState().auth.user?.id === uid
    const parent = slot.current!
    const root = parent.shadowRoot ?? parent.attachShadow({ mode: 'open' })
    const host = document.createElement('div')
    const overlay = host.attachShadow({ mode: 'open' })
    // Only the fixed local SVG templates enter these shadow trees.
    root.innerHTML = style + dock
    overlay.innerHTML = style + modal
    document.body.append(host)
    const entry = root.querySelector('button')!
    const backdrop = overlay.querySelector<HTMLElement>('#modal-backdrop')!
    const card = overlay.querySelector<HTMLElement>('#reward-modal')!
    const close = overlay.querySelector<HTMLButtonElement>('#modal-close-btn')!
    const view = overlay.querySelector<HTMLButtonElement>('#open-reward-btn')!
    const dismiss = overlay.querySelector<HTMLButtonElement>('#dismiss-btn')!
    const gift = overlay.querySelector<SVGElement>('#modal-gift-svg')!
    const title = t('Annual recap')
    entry.setAttribute('aria-label', title)
    view.textContent = t('View annual recap')
    let animation: Animation | undefined
    let active = false
    let frame: HTMLIFrameElement | undefined
    let busy = false
    let inviting = false
    let report: Record<string, unknown> | undefined
    let previous = ''
    const lock = () => {
      previous = document.body.style.overflow
      document.body.style.overflow = 'hidden'
    }
    const unlock = () => {
      document.body.style.overflow = previous
    }
    const transition = (expand: boolean) => {
      if (animation || frame || active === expand) return
      active = expand
      if (expand) lock()
      backdrop.classList.remove('is-closed')
      card.style.visibility = 'hidden'
      entry.classList.add('is-hidden-slot')
      const cardRect = card.getBoundingClientRect()
      const bounds = (r: DOMRect, radius: number) => ({
        left: r.left + 'px',
        top: r.top + 'px',
        width: r.width + 'px',
        height: r.height + 'px',
        borderRadius: radius + 'px',
      })
      const from = bounds(cardRect, 22)
      const to = bounds(entry.getBoundingClientRect(), 9)
      const lift = {
        left: cardRect.left + cardRect.width * 0.03 + 'px',
        top: Math.max(20, cardRect.top - 34) + 'px',
        width: cardRect.width * 0.94 + 'px',
        height: cardRect.height * 0.88 + 'px',
        borderRadius: '20px',
        offset: 0.24,
      }
      if (!expand) backdrop.classList.add('is-closed')
      const ghost = document.createElement('div')
      ghost.className = 'morph-ghost'
      const clone = gift.cloneNode(true) as SVGElement
      clone.removeAttribute('class')
      clone.removeAttribute('id')
      ghost.append(clone)
      overlay.append(ghost)
      animation = ghost.animate(expand ? [to, from] : [from, lift, to], {
        duration: matchMedia('(prefers-reduced-motion: reduce)').matches
          ? 0
          : expand
            ? 440
            : 540,
        easing: 'cubic-bezier(0.22,1,0.36,1)',
        fill: 'forwards',
      })
      animation.onfinish = () => {
        ghost.remove()
        animation = undefined
        if (expand) {
          card.style.visibility = 'visible'
          close.focus()
        } else {
          unlock()
          entry.classList.remove('is-hidden-slot', 'dock-bounce', 'sheen')
          void entry.offsetWidth
          entry.classList.add('dock-bounce', 'sheen')
          entry.focus()
        }
      }
    }
    const leave = () => {
      if (!frame) return
      setInvite(undefined)
      frame.remove()
      frame = undefined
      report = undefined
      entry.classList.remove('is-hidden-slot')
      active = false
      unlock()
      entry.focus()
    }
    const key = (e: KeyboardEvent) => {
      if (!active) return
      if (e.key === 'Escape') {
        if (frame) leave()
        else transition(false)
      }
      if (e.key === 'Tab' && !frame) {
        if (e.shiftKey && overlay.activeElement === close) {
          e.preventDefault()
          dismiss.focus()
        } else if (!e.shiftKey && overlay.activeElement === dismiss) {
          e.preventDefault()
          close.focus()
        }
      }
    }
    const receive = async (e: MessageEvent) => {
      if (!current() || !frame || e.source !== frame.contentWindow || !report)
        return
      if (e.data?.type === 'annual:ready') {
        const svg = Array.from(icon.current?.children ?? [])
          .find(
            (node) =>
              node.getAttribute('data-model') === report?.favoriteModelKey
          )
          ?.querySelector('svg')
        frame.contentWindow?.postMessage(
          {
            type: 'annual:init',
            report,
            icon: svg ? new XMLSerializer().serializeToString(svg) : null,
          },
          '*'
        )
      }
      if (e.data?.type === 'annual:invite' && !inviting) {
        const target = frame
        inviting = true
        try {
          const { data } = await api.get('/api/user/aff', {
            skipBusinessError: true,
            disableDuplicate: true,
            skipErrorHandler: true,
          })
          if (
            !data.success ||
            typeof data.data !== 'string' ||
            !data.data.trim()
          )
            throw Error()
          const user = useAuthStore.getState().auth.user
          if (current() && frame === target && user?.id === uid)
            setInvite({
              target,
              code: data.data.trim(),
              nickname: user.display_name?.trim() || '星海旅人',
            })
        } catch {
          if (current() && frame === target)
            target.contentWindow?.postMessage({ type: 'annual:invite' }, '*')
        } finally {
          inviting = false
        }
        return
      }
      if (e.data?.type === 'annual:festive') {
        const target = frame
        let image: Blob | undefined
        try {
          const result = await fetch('/annual-recap-2026-festive.jpg', {
            credentials: 'omit',
          })
          if (result.ok) image = await result.blob()
        } catch {
          /* The viewer offers a retry without losing the report. */
        }
        if (current() && frame === target)
          target.contentWindow?.postMessage(
            { type: 'annual:festive', image },
            '*'
          )
        return
      }
      if (e.data?.type === 'annual:close') leave()
      // A preview opened before launch must never post a claim, even after launch.
      if (report?.preview) return
      if (e.data?.type !== 'annual:claim' || busy || !report || report.claimed)
        return
      const origin = frame
      busy = true
      let claimed = false
      let message = t('Unable to confirm. Please retry.')
      try {
        const result = await api.post(
          base + 'claim',
          {},
          {
            skipBusinessError: true,
            disableDuplicate: true,
            skipErrorHandler: true,
          }
        )
        claimed = !!result.data.success && !!result.data.data?.claimed
        if (result.data.message === 'wallet_limit')
          message = t('Wallet limit reached. Try again after spending.')
      } catch {
        try {
          if (current())
            claimed = !!(
              await api.get(base + 'status', {
                skipBusinessError: true,
                disableDuplicate: true,
                skipErrorHandler: true,
              })
            ).data.data?.claimed
        } catch {
          /* the next attempt returns the original receipt */
        }
      } finally {
        busy = false
        if (current() && frame === origin && report) {
          report.claimed = claimed
          frame?.contentWindow?.postMessage(
            { type: 'annual:result', claimed, message },
            '*'
          )
        }
      }
      if (claimed && current()) {
        try {
          const self = await getSelf()
          if (current() && self.success && self.data?.id === uid)
            useAuthStore.getState().auth.setUser(self.data)
        } catch {
          /* Already committed. A balance refresh must never trigger a second payout. */
        }
      }
    }
    window.addEventListener('message', receive)
    window.addEventListener('keydown', key)
    close.onclick = dismiss.onclick = () => transition(false)
    backdrop.onclick = (e) => {
      if (e.target === backdrop) transition(false)
    }
    entry.onclick = () => transition(true)
    view.onclick = async () => {
      if (!current() || view.disabled || frame || animation || busy) return
      view.disabled = true
      gift.classList.add('pulse')
      try {
        const [result, page] = await Promise.all([
          api.get(base + 'report', {
            skipBusinessError: true,
            disableDuplicate: true,
            skipErrorHandler: true,
          }),
          fetch('/annual-recap-2026.html', { credentials: 'omit' }),
        ])
        if (!result.data.success || !page.ok) throw Error()
        const html = await page.text()
        if (!html.includes('annual:ready')) throw Error()
        if (!current() || !active || animation) return
        report = result.data.data
        frame = document.createElement('iframe')
        frame.title = title
        frame.sandbox.add('allow-scripts', 'allow-downloads')
        frame.style.cssText =
          'position:fixed;inset:0;width:100%;height:100%;border:0;z-index:100080;background:#05070c'
        frame.srcdoc = html
        backdrop.classList.add('is-closed')
        overlay.append(frame)
        frame.focus()
      } catch {
        view.textContent = t('Unable to confirm. Please retry.')
      } finally {
        view.disabled = false
        gift.classList.remove('pulse')
      }
    }
    if (auto) transition(true)
    return () => {
      ended = true
      animation?.cancel()
      if (active) unlock()
      window.removeEventListener('keydown', key)
      window.removeEventListener('message', receive)
      root.replaceChildren()
      host.remove()
    }
  }, [uid, auto, t])
  return (
    <>
      <span ref={slot} className='shrink-0' />
      <span ref={icon} hidden>
        {invite && (
          <QRCodeSVG
            ref={qr}
            value={inviteURL(invite.code)}
            size={210}
            level='M'
            marginSize={4}
          />
        )}
        {Object.entries(icons).map(([key, Icon]) => (
          <span key={key} data-model={key}>
            <Icon size={64} />
          </span>
        ))}
      </span>
    </>
  )
}
