import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { listNotifications, UnauthorizedError, type Notification, type User } from './api'
import { getAvatarStyle, getInitials } from './avatar'
import { timeAgo } from './time'

type InboxState = {
  forUserId: string
  items: Notification[]
  loading: boolean
  error: string | null
}

function BellEmptyIcon() {
  return (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M6.5 10a5.5 5.5 0 1 1 11 0c0 4.5 2 6.5 2 6.5h-15s2-2 2-6.5Z"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinejoin="round"
      />
      <path d="M10 19.5a2 2 0 0 0 4 0" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
    </svg>
  )
}

export default function Notifications({
  userId,
  users,
  getToken,
  onLogin,
  onUnknownActors,
}: {
  /** Who is logged in ('' if nobody): the inbox shown always belongs to this user. */
  userId: string
  users: User[]
  /** The caller's current access token, or null if the session is over. */
  getToken: () => Promise<string | null>
  onLogin: () => void
  /** Called once per load when the inbox names people missing from `users` (e.g. someone who just signed up). */
  onUnknownActors?: () => void
}) {
  const [inbox, setInbox] = useState<InboxState>({
    forUserId: userId,
    items: [],
    loading: Boolean(userId),
    error: null,
  })
  const requestIdRef = useRef(0)
  const mountedRef = useRef(true)
  // The latest getToken, without making loadInbox (and the load effect) change on every render.
  const getTokenRef = useRef(getToken)
  const usersRef = useRef(users)
  const onUnknownActorsRef = useRef(onUnknownActors)
  useEffect(() => {
    getTokenRef.current = getToken
    usersRef.current = users
    onUnknownActorsRef.current = onUnknownActors
  }, [getToken, users, onUnknownActors])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      requestIdRef.current += 1
    }
  }, [])

  const usersById = useMemo(() => {
    const map: Record<string, User> = {}
    for (const u of users) {
      map[u.id] = u
    }
    return map
  }, [users])

  const loadInbox = useCallback((targetUserId: string) => {
    if (!targetUserId) {
      requestIdRef.current += 1
      setInbox({ forUserId: '', items: [], loading: false, error: null })
      return
    }
    const reqId = ++requestIdRef.current
    setInbox((prev) => ({
      forUserId: targetUserId,
      items: prev.forUserId === targetUserId ? prev.items : [],
      loading: true,
      error: null,
    }))
    getTokenRef.current()
      .then((token) => {
        if (!token) throw new UnauthorizedError()
        return listNotifications(token)
      })
      .then((list) => {
        if (!mountedRef.current || reqId !== requestIdRef.current) return
        setInbox({ forUserId: targetUserId, items: list, loading: false, error: null })
        const known = new Set(usersRef.current.map((u) => u.id))
        if (list.some((n) => n.actor_id && !known.has(n.actor_id))) onUnknownActorsRef.current?.()
      })
      .catch((err: Error) => {
        if (!mountedRef.current || reqId !== requestIdRef.current) return
        setInbox({ forUserId: targetUserId, items: [], loading: false, error: err.message })
      })
  }, [])

  useEffect(() => {
    if (!userId) {
      requestIdRef.current += 1
      return
    }
    const reqId = ++requestIdRef.current
    getTokenRef.current()
      .then((token) => {
        if (!token) throw new UnauthorizedError()
        return listNotifications(token)
      })
      .then((list) => {
        if (!mountedRef.current || reqId !== requestIdRef.current) return
        setInbox({ forUserId: userId, items: list, loading: false, error: null })
        const known = new Set(usersRef.current.map((u) => u.id))
        if (list.some((n) => n.actor_id && !known.has(n.actor_id))) onUnknownActorsRef.current?.()
      })
      .catch((err: Error) => {
        if (!mountedRef.current || reqId !== requestIdRef.current) return
        setInbox({ forUserId: userId, items: [], loading: false, error: err.message })
      })
  }, [userId])

  if (!userId) {
    return (
      <div className="stage-empty-wrap">
        <div className="stage-card stage-empty">
          <span className="empty-icon">
            <BellEmptyIcon />
          </span>
          <h2>Your Notifications</h2>
          <p className="muted">Log in to see who followed you.</p>
          <div className="empty-actions">
            <button type="button" className="btn-primary" onClick={onLogin}>
              Log in
            </button>
          </div>
        </div>
      </div>
    )
  }

  // Never render stale items from another profile even for a single frame during rerender.
  const isCurrentUser = inbox.forUserId === userId
  const visibleItems = isCurrentUser ? inbox.items : []
  const visibleError = isCurrentUser ? inbox.error : null
  const isLoading = !isCurrentUser || inbox.loading

  return (
    <section className="notifications-wrap" aria-label="Notifications">
      <div className="notifications-card">
        <header className="notifications-head">
          <h2>Notifications</h2>
          <button
            type="button"
            className="btn-secondary btn-sm"
            onClick={() => loadInbox(userId)}
          >
            Refresh notifications
          </button>
        </header>

        {visibleError && (
          <div className="banner banner-error" role="alert">
            {visibleError}
          </div>
        )}

        {!isLoading && !visibleError && visibleItems.length === 0 ? (
          <div className="notifications-empty">
            <span className="empty-icon">
              <BellEmptyIcon />
            </span>
            <p className="muted">No notifications yet</p>
          </div>
        ) : visibleItems.length > 0 ? (
          <ul className="notifications-list">
            {visibleItems.map((n) => {
              const actor = usersById[n.actor_id]
              const actorName = actor ? actor.display_name || actor.username : 'Someone'
              const message =
                n.type === 'post.created'
                  ? `${actorName} shared a new moment`
                  : `${actorName} followed you`
              return (
                <li key={n.id} className="notification-row">
                  <span
                    className="avatar avatar-md"
                    style={getAvatarStyle(n.actor_id || n.id)}
                    aria-hidden="true"
                  >
                    {getInitials(actorName)}
                  </span>
                  <div className="notification-body">
                    <span className="notification-text">{message}</span>
                    <time className="mono notification-time" dateTime={n.created_at}>
                      {timeAgo(n.created_at)}
                    </time>
                  </div>
                </li>
              )
            })}
          </ul>
        ) : isLoading ? (
          <p className="muted small-note">Loading notifications...</p>
        ) : null}
      </div>
    </section>
  )
}
