// Login through any standard OpenID Connect server: Cognito on AWS, a fake one locally.
// This is the only file that knows about oidc-client-ts; the rest of the app asks for a token.
import { UserManager, WebStorageStateStore } from 'oidc-client-ts'

let manager: UserManager | null = null
const expiredListeners = new Set<() => void>()

function home(): string {
  return `${window.location.origin}/`
}

// Built on first use so that tests and a page without login settings still load.
function userManager(): UserManager {
  if (manager) return manager
  const authority = import.meta.env.VITE_AUTH_AUTHORITY
  const clientId = import.meta.env.VITE_AUTH_CLIENT_ID
  if (!authority || !clientId) {
    throw new Error('Login is not configured (VITE_AUTH_AUTHORITY, VITE_AUTH_CLIENT_ID)')
  }
  manager = new UserManager({
    authority,
    client_id: clientId,
    redirect_uri: home(),
    post_logout_redirect_uri: home(),
    response_type: 'code', // authorization code flow; oidc-client-ts always adds PKCE
    scope: 'openid profile',
    // sessionStorage: each tab or window has its own login, so two windows can be two users.
    userStore: new WebStorageStateStore({ store: window.sessionStorage }),
    automaticSilentRenew: true,
  })
  return manager
}

/** Sends the browser to the login page. */
export async function login(): Promise<void> {
  await userManager().signinRedirect()
}

/** Forgets the tokens here, then ends the session at the login server too. */
export async function logout(): Promise<void> {
  const mgr = userManager()
  const cognitoLogout = import.meta.env.VITE_AUTH_LOGOUT_URL
  if (cognitoLogout) {
    // Cognito's /logout isn't in its discovery document and wants client_id + logout_uri.
    await mgr.removeUser()
    const params = new URLSearchParams({ client_id: import.meta.env.VITE_AUTH_CLIENT_ID, logout_uri: home() })
    window.location.assign(`${cognitoLogout}?${params}`)
    return
  }
  await mgr.signoutRedirect()
}

let callback: Promise<void> | null = null

/**
 * If the page was opened by the login server's redirect (?code=&state=), finish logging in.
 * Safe to call more than once (React runs effects twice in development): the one-time code is
 * exchanged only once and every caller waits for that same exchange.
 */
export function completeLoginIfCallback(): Promise<void> {
  if (callback) return callback
  const params = new URLSearchParams(window.location.search)
  if (!params.has('code') || !params.has('state')) return Promise.resolve()
  callback = (async () => {
    try {
      await userManager().signinRedirectCallback()
    } finally {
      // Never leave the one-time code in the address bar or history.
      window.history.replaceState(null, '', window.location.pathname)
    }
  })()
  return callback
}

/** The current access token, renewed silently if it has expired; null if not logged in. */
export async function getAccessToken(): Promise<string | null> {
  const mgr = userManager()
  const user = await mgr.getUser()
  if (!user) return null
  if (!user.expired) return user.access_token
  try {
    const renewed = await mgr.signinSilent()
    if (renewed && !renewed.expired) return renewed.access_token
  } catch {
    // fall through: the session is over
  }
  await mgr.removeUser()
  for (const cb of expiredListeners) cb()
  return null
}

/** Calls cb when a session ends because its token could not be renewed. Returns an unsubscribe. */
export function onSessionExpired(cb: () => void): () => void {
  expiredListeners.add(cb)
  return () => {
    expiredListeners.delete(cb)
  }
}
