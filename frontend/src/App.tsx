import { useCallback, useEffect, useMemo, useState, type FormEvent } from 'react'
import {
  createPost,
  createUser,
  fanoutPost,
  followUser,
  getFeed,
  listFollowers,
  listPosts,
  listUsers,
  unfollowUser,
  type Post,
  type User,
} from './api'
import { getAvatarStyle, getInitials } from './avatar'

const MAX_CAPTION = 2200
const relative = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' })

function timeAgo(iso: string): string {
  const seconds = Math.round((new Date(iso).getTime() - Date.now()) / 1000)
  if (Math.abs(seconds) < 60) return relative.format(seconds, 'second')
  const minutes = Math.round(seconds / 60)
  if (Math.abs(minutes) < 60) return relative.format(minutes, 'minute')
  const hours = Math.round(minutes / 60)
  if (Math.abs(hours) < 24) return relative.format(hours, 'hour')
  return relative.format(Math.round(hours / 24), 'day')
}

type FeedTab = 'all' | 'home'
type Theme = 'light' | 'dark'

function getInitialTheme(): Theme {
  if (typeof window !== 'undefined') {
    try {
      const saved = window.localStorage.getItem('snapshot-theme')
      if (saved === 'light' || saved === 'dark') {
        return saved
      }
    } catch {
      // Ignore storage access failures.
    }
    if (
      typeof window.matchMedia === 'function' &&
      window.matchMedia('(prefers-color-scheme: dark)').matches
    ) {
      return 'dark'
    }
  }
  return 'light'
}

function ApertureIcon() {
  return (
    <svg width="22" height="22" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <rect x="2.5" y="4.5" width="19" height="15" rx="4" stroke="currentColor" strokeWidth="1.8" />
      <circle cx="12" cy="12" r="4.2" stroke="currentColor" strokeWidth="1.8" />
      <circle cx="17.5" cy="8" r="1" fill="currentColor" />
    </svg>
  )
}

function ThemeIcon({ theme }: { theme: Theme }) {
  if (theme === 'dark') {
    return (
      <svg width="17" height="17" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="12" cy="12" r="4.5" stroke="currentColor" strokeWidth="1.8" />
        <path
          d="M12 2.5v2.2M12 19.3v2.2M4.9 4.9l1.6 1.6M17.5 17.5l1.6 1.6M2.5 12h2.2M19.3 12h2.2M4.9 19.1l1.6-1.6M17.5 6.5l1.6-1.6"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
        />
      </svg>
    )
  }
  return (
    <svg width="17" height="17" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M20.3 14.5A8.5 8.5 0 0 1 9.5 3.7a8.5 8.5 0 1 0 10.8 10.8Z"
        stroke="currentColor"
        strokeWidth="1.8"
        strokeLinejoin="round"
      />
    </svg>
  )
}

function Avatar({ seed, label, size = 'md' }: { seed: string; label: string; size?: 'sm' | 'md' }) {
  return (
    <span className={`avatar avatar-${size}`} style={getAvatarStyle(seed)} aria-hidden="true">
      {getInitials(label)}
    </span>
  )
}

export default function App() {
  const [theme, setTheme] = useState<Theme>(getInitialTheme)
  const [users, setUsers] = useState<User[]>([])
  const [currentUserId, setCurrentUserId] = useState('')
  const [following, setFollowing] = useState<Record<string, boolean>>({})
  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [creatingUser, setCreatingUser] = useState(false)

  const [posts, setPosts] = useState<Post[]>([])
  const [homePosts, setHomePosts] = useState<Post[]>([])
  const [tab, setTab] = useState<FeedTab>('all')
  const [caption, setCaption] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [publishedNote, setPublishedNote] = useState<string | null>(null)

  useEffect(() => {
    document.documentElement.dataset.theme = theme
    try {
      window.localStorage.setItem('snapshot-theme', theme)
    } catch {
      // Ignore storage access failures.
    }
  }, [theme])

  const usersById = useMemo(() => {
    const map: Record<string, User> = {}
    for (const u of users) {
      map[u.id] = u
    }
    return map
  }, [users])

  useEffect(() => {
    listPosts()
      .then(setPosts)
      .catch((e: Error) => setError(e.message))
    listUsers()
      .then(setUsers)
      .catch(() => {
        // Keep All Posts functional even if user-service is unreachable.
      })
  }, [])

  // Refresh which users the active user is following whenever the active user or user list changes.
  useEffect(() => {
    const others = currentUserId ? users.filter((u) => u.id !== currentUserId) : []
    if (others.length === 0) {
      return
    }
    let cancelled = false
    Promise.all(
      others.map(async (u) => {
        const ids = await listFollowers(u.id).catch((): string[] => [])
        return [u.id, ids.includes(currentUserId)] as const
      }),
    ).then((entries) => {
      if (cancelled) return
      const next: Record<string, boolean> = {}
      for (const [id, isFollowing] of entries) {
        next[id] = isFollowing
      }
      setFollowing(next)
    })
    return () => {
      cancelled = true
    }
  }, [currentUserId, users])

  const loadHomeFeed = useCallback(async (userId: string) => {
    if (!userId) {
      setHomePosts([])
      return
    }
    try {
      setError(null)
      const list = await getFeed(userId)
      setHomePosts(list)
    } catch (err) {
      setError((err as Error).message)
    }
  }, [])

  useEffect(() => {
    if (tab !== 'home' || !currentUserId) {
      return
    }
    let cancelled = false
    getFeed(currentUserId)
      .then((list) => {
        if (!cancelled) setHomePosts(list)
      })
      .catch((e: Error) => {
        if (!cancelled) setError(e.message)
      })
    return () => {
      cancelled = true
    }
  }, [tab, currentUserId])

  async function onCreateUser(e: FormEvent) {
    e.preventDefault()
    setCreatingUser(true)
    setError(null)
    try {
      const user = await createUser(username, displayName)
      setUsers((prev) => [user, ...prev])
      setCurrentUserId(user.id)
      setFollowing({})
      setUsername('')
      setDisplayName('')
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setCreatingUser(false)
    }
  }

  async function onToggleFollow(targetId: string) {
    if (!currentUserId) return
    setError(null)
    const currentlyFollowing = Boolean(following[targetId])
    try {
      if (currentlyFollowing) {
        await unfollowUser(targetId, currentUserId)
      } else {
        await followUser(targetId, currentUserId)
      }
      setFollowing((prev) => ({ ...prev, [targetId]: !currentlyFollowing }))
    } catch (err) {
      setError((err as Error).message)
    }
  }

  async function onSubmitPost(e: FormEvent) {
    e.preventDefault()
    setSubmitting(true)
    setError(null)
    setPublishedNote(null)
    try {
      const post = await createPost(caption, currentUserId || undefined)
      let note = 'Published'
      if (currentUserId) {
        const { fanned_out_to } = await fanoutPost(currentUserId, post.id)
        note =
          fanned_out_to === 1
            ? 'Published · sent to 1 follower'
            : `Published · sent to ${fanned_out_to} followers`
      }
      setPosts((prev) => [post, ...prev])
      setCaption('')
      setPublishedNote(note)
      if (tab === 'home' && currentUserId) {
        await loadHomeFeed(currentUserId)
      }
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  const activeUser = currentUserId ? usersById[currentUserId] : undefined
  const displayedPosts = tab === 'home' ? homePosts : posts
  const otherUsers = users.filter((u) => u.id !== currentUserId)
  const nearLimit = caption.length >= 1900

  return (
    <div className="app">
      <header className="topbar">
        <div className="topbar-inner">
          <div className="brand">
            <span className="brand-mark">
              <ApertureIcon />
            </span>
            <span className="brand-text">
              <h1>Snapshot</h1>
              <span className="brand-tag">journal</span>
            </span>
          </div>

          <div className="tabs" role="tablist" aria-label="Feed view">
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'all'}
              className={tab === 'all' ? 'tab tab-active' : 'tab'}
              onClick={() => setTab('all')}
            >
              All Posts
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === 'home'}
              disabled={!currentUserId}
              className={tab === 'home' ? 'tab tab-active' : 'tab'}
              onClick={() => setTab('home')}
            >
              Home Feed
            </button>
          </div>

          <div className="topbar-actions">
            <div className="active-pill" title={activeUser ? `@${activeUser.username}` : 'Guest'}>
              {activeUser ? (
                <>
                  <Avatar seed={activeUser.id} label={activeUser.display_name || activeUser.username} size="sm" />
                  <span className="mono">@{activeUser.username}</span>
                </>
              ) : (
                <span className="mono muted">Guest</span>
              )}
            </div>
            <button
              type="button"
              className="icon-btn"
              aria-label="Toggle theme"
              title={theme === 'dark' ? 'Switch to Daylight Print' : 'Switch to Darkroom'}
              onClick={() => setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'))}
            >
              <ThemeIcon theme={theme} />
            </button>
          </div>
        </div>
      </header>

      <div className="shell">
        <main className="feed-column">
          <form className="card composer-card" onSubmit={onSubmitPost}>
            <div className="composer-top">
              {activeUser ? (
                <Avatar seed={activeUser.id} label={activeUser.display_name || activeUser.username} />
              ) : (
                <span className="avatar avatar-md avatar-guest" aria-hidden="true">
                  <ApertureIcon />
                </span>
              )}
              <div className="composer-input-wrap">
                <label htmlFor="caption" className="sr-only">
                  Caption
                </label>
                <textarea
                  id="caption"
                  value={caption}
                  onChange={(e) => {
                    setCaption(e.target.value)
                    if (publishedNote) setPublishedNote(null)
                  }}
                  maxLength={MAX_CAPTION}
                  rows={3}
                  placeholder={
                    activeUser
                      ? `Share a moment as @${activeUser.username}...`
                      : 'Share a moment...'
                  }
                />
              </div>
            </div>

            <div className="composer-footer">
              <div className="composer-hints">
                <span className={nearLimit ? 'mono counter counter-warn' : 'mono counter'}>
                  {caption.length} / {MAX_CAPTION}
                </span>
                <span className="muted">
                  {activeUser ? `Posting as @${activeUser.username}` : 'Posting anonymously'}
                </span>
              </div>
              <button type="submit" className="btn-primary" disabled={submitting}>
                {submitting ? 'Posting...' : 'Post'}
              </button>
            </div>

            {error && (
              <div className="banner banner-error" role="alert">
                {error}
              </div>
            )}
            {publishedNote && !error && (
              <div className="banner banner-ok" role="status">
                {publishedNote}
              </div>
            )}
          </form>

          <div className="feed-header">
            <div className="feed-title-group">
              <h2>{tab === 'home' ? 'Your home feed' : 'All moments'}</h2>
              <span className="count-badge mono">{displayedPosts.length}</span>
            </div>
            {tab === 'home' && currentUserId && (
              <button
                type="button"
                className="btn-secondary btn-sm"
                onClick={() => void loadHomeFeed(currentUserId)}
              >
                Refresh
              </button>
            )}
          </div>

          {displayedPosts.length === 0 ? (
            <div className="card empty-card">
              <p className="empty-title">
                {tab === 'home' ? 'Your home feed is quiet' : 'No moments shared yet'}
              </p>
              <p className="muted">
                {tab === 'home'
                  ? 'Follow a profile in the sidebar and have them publish a moment to see it delivered here via Redis & gRPC.'
                  : 'Write a caption above to publish the first frame.'}
              </p>
              {tab === 'home' && (
                <button type="button" className="btn-secondary btn-sm" onClick={() => setTab('all')}>
                  Browse All Posts
                </button>
              )}
            </div>
          ) : (
            <ul className="post-list">
              {displayedPosts.map((post) => {
                const author = post.author_id ? usersById[post.author_id] : undefined
                const authorHandle = author
                  ? `@${author.username}`
                  : post.author_id
                    ? `@${post.author_id}`
                    : 'anonymous'
                const authorTitle = author ? author.display_name : authorHandle
                return (
                  <li key={post.id} className="card post-card">
                    <div className="post-header">
                      <div className="post-author-group">
                        <Avatar
                          seed={post.author_id || post.id}
                          label={author ? author.display_name || author.username : 'AN'}
                        />
                        <div className="post-author-meta">
                          <span className="post-author-name">{authorTitle}</span>
                          <span className="mono post-handle">{authorHandle}</span>
                        </div>
                      </div>
                      <time className="mono post-time" dateTime={post.created_at}>
                        {timeAgo(post.created_at)}
                      </time>
                    </div>

                    <p className="post-caption">{post.caption}</p>

                    <div className="post-exif">
                      <span className="exif-tag">
                        <span className="exif-dot" aria-hidden="true" />
                        <span className="mono">#{post.id.slice(0, 6)}</span>
                      </span>
                      <span className="mono muted">
                        {tab === 'home' ? 'Home feed' : 'Public stream'}
                      </span>
                    </div>
                  </li>
                )
              })}
            </ul>
          )}
        </main>

        <aside className="sidebar">
          <section className="card sidebar-card" aria-label="Users">
            <div className="sidebar-section">
              <div className="section-heading">
                <h2>Profile</h2>
                <span className="mono muted">{users.length} active</span>
              </div>

              <div className="field">
                <label htmlFor="acting-as">Acting as</label>
                <select
                  id="acting-as"
                  value={currentUserId}
                  onChange={(e) => {
                    const next = e.target.value
                    setCurrentUserId(next)
                    setFollowing({})
                    if (!next && tab === 'home') {
                      setTab('all')
                    }
                  }}
                >
                  <option value="">Anonymous (no user)</option>
                  {users.map((u) => (
                    <option key={u.id} value={u.id}>
                      @{u.username} ({u.display_name})
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <div className="divider" />

            <form className="sidebar-form" onSubmit={onCreateUser}>
              <h3 className="subheading">New profile</h3>
              <input
                aria-label="Username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
                placeholder="username (e.g. alice)"
                maxLength={32}
              />
              <input
                aria-label="Display name"
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                placeholder="Display name (optional)"
                maxLength={64}
              />
              <button type="submit" className="btn-secondary btn-full" disabled={creatingUser}>
                {creatingUser ? 'Creating...' : 'Create user'}
              </button>
            </form>
          </section>

          <section className="card sidebar-card people-card" aria-label="People">
            <div className="section-heading">
              <h2>People</h2>
              {currentUserId && <span className="mono muted">follow graph</span>}
            </div>

            {!currentUserId ? (
              <p className="muted small-note">
                Select or create a profile above to follow people and build your Home Feed.
              </p>
            ) : otherUsers.length === 0 ? (
              <p className="muted small-note">
                Create a second profile above so you can follow someone.
              </p>
            ) : (
              <div className="people-list">
                {otherUsers.map((u) => {
                  const isFollowing = Boolean(following[u.id])
                  return (
                    <div key={u.id} className="person-row">
                      <div className="person-info">
                        <Avatar seed={u.id} label={u.display_name || u.username} size="sm" />
                        <div className="person-names">
                          <span className="person-display">{u.display_name}</span>
                          <span className="mono person-handle">@{u.username}</span>
                        </div>
                      </div>
                      <button
                        type="button"
                        className={isFollowing ? 'btn-secondary btn-sm' : 'btn-primary btn-sm'}
                        onClick={() => void onToggleFollow(u.id)}
                      >
                        {isFollowing ? 'Unfollow' : 'Follow'}
                      </button>
                    </div>
                  )
                })}
              </div>
            )}
          </section>
        </aside>
      </div>
    </div>
  )
}
