// Node 22+. Place this loopback-only example behind an HTTPS reverse proxy.
// This is a single-process demonstration. Production apps need durable secret storage.
import { createServer } from 'node:http'
import { randomBytes, createHash, createPublicKey, verify } from 'node:crypto'

const issuer = process.env.OAUTH2_ISSUER
const client = process.env.CLIENT_ID
const secret = process.env.CLIENT_SECRET
const callback = process.env.CALLBACK_URL
const groups = (process.env.GROUPS_TO_REQUEST ?? '').split(',').map(x => x.trim()).filter(Boolean)
const port = Number(process.env.PORT || 28341)
if (!issuer || new URL(issuer).origin !== issuer || !issuer.startsWith('https://') ||
    !client || !secret || !callback || !callback.startsWith('https://') ||
    new URL(callback).pathname !== '/callback' || port < 10000 || port > 65535) {
  throw Error('Check OAUTH2_ISSUER, CLIENT_ID, CLIENT_SECRET, CALLBACK_URL and PORT')
}
const basic = 'Basic ' + Buffer.from(client + ':' + secret).toString('base64')
const random = () => randomBytes(32).toString('base64url')
const pending = new Map()
const vault = new Map()
setInterval(() => {
  for (const [k, v] of pending) if (v.deadline < Date.now()) pending.delete(k)
}, 60000).unref()

async function request(endpoint, options = {}) {
  const url = new URL(endpoint)
  if (url.origin !== issuer) throw Error('Unexpected issuer')
  const r = await fetch(url, { ...options, redirect: 'error', signal: AbortSignal.timeout(10000) })
  if (!r.ok) throw Error('Provider rejected request')
  return r.json()
}

const metadata = await request(issuer + '/.well-known/openid-configuration')
if (metadata.issuer !== issuer) throw Error('Issuer mismatch')

async function authenticate(encoded, nonce) {
  const parts = encoded.split('.')
  if (parts.length !== 3) throw Error()
  const [header, body, signature] = parts
  const h = JSON.parse(Buffer.from(header, 'base64url'))
  if (h.alg !== 'RS256' || !h.kid) throw Error()
  const { keys } = await request(metadata.jwks_uri)
  const jwk = keys.find(k => k.kid === h.kid && k.kty === 'RSA' && k.alg === 'RS256' && k.use === 'sig')
  if (!jwk || !verify('RSA-SHA256', Buffer.from(header + '.' + body),
      createPublicKey({ key: jwk, format: 'jwk' }), Buffer.from(signature, 'base64url'))) throw Error()
  const claims = JSON.parse(Buffer.from(body, 'base64url'))
  const now = Date.now() / 1000
  if (claims.iss !== issuer || claims.aud !== client || !claims.sub || claims.nonce !== nonce ||
      !Number.isFinite(claims.exp) || claims.exp <= now || !Number.isFinite(claims.iat) ||
      claims.iat > now + 30 || claims.iat < now - 330) throw Error()
  return claims.sub
}

async function serve(req, res) {
  res.setHeader('Cache-Control', 'no-store')
  res.setHeader('Referrer-Policy', 'no-referrer')
  res.setHeader('Content-Type', 'text/plain; charset=utf-8')
  res.setHeader('Content-Security-Policy', "default-src 'none'; frame-ancestors 'none'")
  const url = new URL(req.url, 'https://localhost')
  if (req.method !== 'GET') return res.writeHead(405).end()
  if (url.pathname === '/') {
    if (pending.size >= 1000) return res.writeHead(429).end()
    const state = random(), verifier = random(), nonce = random(), binding = random()
    pending.set(state, { verifier, nonce, binding, deadline: Date.now() + 600000 })
    res.setHeader('Set-Cookie', '__Host-login-' + state + '=' + binding + '; Secure; HttpOnly; SameSite=Lax; Path=/; Max-Age=600')
    const target = new URL(metadata.authorization_endpoint)
    if (target.origin !== issuer) throw Error()
    target.search = new URLSearchParams({
      client_id: client, redirect_uri: callback, response_type: 'code', state, nonce,
      scope: groups.length ? 'openid keys:issue' : 'openid',
      code_challenge_method: 'S256',
      code_challenge: createHash('sha256').update(verifier).digest('base64url'),
    })
    return res.writeHead(302, { Location: target.href }).end()
  }
  if (url.pathname !== '/callback') return res.writeHead(404).end()
  const q = url.searchParams, state = q.get('state'), flow = pending.get(state)
  if (!flow || q.getAll('state').length !== 1 || flow.deadline < Date.now() ||
      !(req.headers.cookie || '').split(/; */).includes('__Host-login-' + state + '=' + flow.binding)) throw Error()
  pending.delete(state)
  res.setHeader('Set-Cookie', '__Host-login-' + state + '=; Secure; HttpOnly; SameSite=Lax; Path=/; Max-Age=0')
  if (q.has('error')) return res.writeHead(403).end('Authorization cancelled')
  if (q.getAll('code').length !== 1) throw Error()
  const token = await request(metadata.token_endpoint, {
    method: 'POST', headers: { Authorization: basic },
    body: new URLSearchParams({ code: q.get('code'), code_verifier: flow.verifier,
      grant_type: 'authorization_code', redirect_uri: callback }),
  })
  const sub = await authenticate(token.id_token, flow.nonce)
  const profile = await request(metadata.userinfo_endpoint, { headers: { Authorization: 'Bearer ' + token.access_token } })
  if (profile.sub !== sub) throw Error()
  const results = []
  if (groups.length && (token.scope ?? '').split(' ').filter(Boolean).includes('keys:issue')) {
    const batch = await request(issuer + '/api/oauth2/group-keys', {
      method: 'POST', headers: { Authorization: basic, 'Content-Type': 'application/json' },
      body: JSON.stringify({ access_token: token.access_token, groups }),
    })
    for (const entry of batch.results) {
      const id = JSON.stringify([issuer, sub, entry.group])
      if (entry.status === 'issued') vault.set(id, entry.key)
      if (entry.status === 'unavailable') vault.delete(id)
      let status = entry.status
      if (vault.has(id)) {
        try {
          await request(issuer + '/v1/models', { headers: { Authorization: 'Bearer ' + vault.get(id) } })
          status += ' (models OK)'
        } catch {
          status += ' (model request failed)'
        }
      } else if (entry.status === 'existing') status += ' (reissue required)'
      results.push(entry.group + ': ' + status)
    }
  }
  res.end(['Signed in', 'Subject: ' + sub, ...results].join('\n'))
}

createServer((req, res) => {
  serve(req, res).catch(() => res.writeHead(400).end('Sign-in failed. Start a new request.'))
}).listen(port, '127.0.0.1')
