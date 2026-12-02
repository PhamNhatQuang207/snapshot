import { afterEach, beforeEach, expect, test, vi } from 'vitest'

// A stand-in for oidc-client-ts's UserManager: records calls, holds one "stored" user.
const oidc = vi.hoisted(() => ({
  user: null as null | { access_token: string; expired: boolean },
  silent: null as null | (() => Promise<{ access_token: string; expired: boolean }>),
  calls: [] as string[],
  store: null as Storage | null,
}))
vi.mock('oidc-client-ts', () => ({
  UserManager: class {
    async signinRedirectCallback() {
      oidc.calls.push('callback')
      oidc.user = { access_token: 'tok-new', expired: false }
    }
    async getUser() {
      return oidc.user
    }
    async signinSilent() {
      oidc.calls.push('silent')
      if (!oidc.silent) throw new Error('no refresh token')
      oidc.user = await oidc.silent()
      return oidc.user
    }
    async signinRedirect() {
      oidc.calls.push('redirect')
    }
    async removeUser() {
      oidc.user = null
    }
  },
  WebStorageStateStore: class {
    constructor(opts?: { store?: Storage }) {
      oidc.store = opts?.store ?? null
    }
  },
}))

beforeEach(() => {
  vi.resetModules()
  vi.stubEnv('VITE_AUTH_AUTHORITY', 'http://localhost:8090/default')
  vi.stubEnv('VITE_AUTH_CLIENT_ID', 'snapshot-local')
  oidc.user = null
  oidc.silent = null
  oidc.calls = []
  oidc.store = null
})

afterEach(() => {
  vi.unstubAllEnvs()
  window.history.replaceState(null, '', '/')
})

test('completeLoginIfCallback finishes the login and cleans the URL', async () => {
  window.history.replaceState(null, '', '/?code=abc&state=xyz')
  const { completeLoginIfCallback, getAccessToken } = await import('./auth')

  await completeLoginIfCallback()

  expect(oidc.calls).toEqual(['callback'])
  expect(window.location.search).toBe('')
  expect(await getAccessToken()).toBe('tok-new')
})

test('completeLoginIfCallback exchanges the code only once when called twice', async () => {
  window.history.replaceState(null, '', '/?code=abc&state=xyz')
  const { completeLoginIfCallback } = await import('./auth')

  await Promise.all([completeLoginIfCallback(), completeLoginIfCallback()])

  expect(oidc.calls).toEqual(['callback'])
})

test('completeLoginIfCallback does nothing without a callback', async () => {
  window.history.replaceState(null, '', '/?tab=home')
  const { completeLoginIfCallback } = await import('./auth')

  await completeLoginIfCallback()

  expect(oidc.calls).toEqual([])
  expect(window.location.search).toBe('?tab=home')
})

test('getAccessToken returns null when nobody is logged in', async () => {
  const { getAccessToken } = await import('./auth')
  expect(await getAccessToken()).toBeNull()
})

test('an expired token is renewed silently', async () => {
  oidc.user = { access_token: 'tok-old', expired: true }
  oidc.silent = async () => ({ access_token: 'tok-renewed', expired: false })
  const { getAccessToken } = await import('./auth')

  expect(await getAccessToken()).toBe('tok-renewed')
})

test('a failed renewal reports the session as expired', async () => {
  oidc.user = { access_token: 'tok-old', expired: true }
  const { getAccessToken, onSessionExpired } = await import('./auth')
  const expired = vi.fn()
  onSessionExpired(expired)

  expect(await getAccessToken()).toBeNull()
  expect(expired).toHaveBeenCalledTimes(1)
})

test('stores the login in localStorage so other tabs stay logged in', async () => {
  const { getAccessToken } = await import('./auth')
  await getAccessToken()
  expect(oidc.store).toBe(window.localStorage)
})
