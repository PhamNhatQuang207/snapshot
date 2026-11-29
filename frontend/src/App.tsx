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

export default function App() {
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
    try {
      const post = await createPost(caption, currentUserId || undefined)
      if (currentUserId) {
        await fanoutPost(currentUserId, post.id)
      }
      setPosts((prev) => [post, ...prev])
      setCaption('')
      if (tab === 'home' && currentUserId) {
        await loadHomeFeed(currentUserId)
      }
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setSubmitting(false)
    }
  }

  const displayedPosts = tab === 'home' ? homePosts : posts
  const otherUsers = users.filter((u) => u.id !== currentUserId)

  return (
    <main>
      <h1>Snapshot</h1>

      <section className="panel" aria-label="Users">
        <form className="inline-form" onSubmit={onCreateUser}>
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
          <button type="submit" disabled={creatingUser}>
            Create user
          </button>
        </form>

        <div className="row">
          <label htmlFor="acting-as">Acting as</label>
          <select
            id="acting-as"
            value={currentUserId}
            onChange={(e) => {
              const next = e.target.value
              setCurrentUserId(next)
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

        {currentUserId && otherUsers.length > 0 && (
          <div className="user-list">
            {otherUsers.map((u) => {
              const isFollowing = Boolean(following[u.id])
              return (
                <div key={u.id} className="user-chip">
                  <span>@{u.username}</span>
                  <button
                    type="button"
                    className={isFollowing ? 'btn-secondary' : ''}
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

      <form onSubmit={onSubmitPost}>
        <label htmlFor="caption">Caption</label>
        <textarea
          id="caption"
          value={caption}
          onChange={(e) => setCaption(e.target.value)}
          maxLength={2200}
          rows={3}
          placeholder="What's happening?"
        />
        <button type="submit" disabled={submitting}>
          Post
        </button>
        {error && <div role="alert">{error}</div>}
      </form>

      <div className="tabs" role="tablist">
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
        {tab === 'home' && currentUserId && (
          <button
            type="button"
            className="btn-secondary"
            onClick={() => void loadHomeFeed(currentUserId)}
          >
            Refresh
          </button>
        )}
      </div>

      {tab === 'home' && displayedPosts.length === 0 ? (
        <p className="muted">
          No posts in your home feed yet. Follow someone and have them create a post!
        </p>
      ) : (
        <ul>
          {displayedPosts.map((post) => {
            const author = post.author_id ? usersById[post.author_id] : undefined
            return (
              <li key={post.id}>
                <p>{post.caption}</p>
                <div className="post-meta">
                  {post.author_id && (
                    <span className="author">
                      @{author ? author.username : post.author_id}
                    </span>
                  )}
                  <time dateTime={post.created_at}>{timeAgo(post.created_at)}</time>
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </main>
  )
}
