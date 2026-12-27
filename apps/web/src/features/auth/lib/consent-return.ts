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
const consentTarget = /^\/oauth-consent\?request=[a-zA-Z0-9_-]{43}$/

// Each external login state and 2FA challenge has its own one-use return path.
export function saveConsentReturn(flow: string, target?: string) {
  if (!target || !consentTarget.test(target)) return
  try {
    sessionStorage.setItem('consent:' + flow, target)
  } catch {
    // Storage is optional. Never substitute an external destination.
  }
}

export function takeConsentReturn(flow: string) {
  try {
    const key = 'consent:' + flow
    const value = sessionStorage.getItem(key)
    sessionStorage.removeItem(key)
    if (value && consentTarget.test(value)) return value
  } catch {
    return undefined
  }
  return undefined
}
