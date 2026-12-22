import { useCallback, useEffect, useMemo, useRef, useState, type ChangeEvent, type FormEvent, type UIEvent } from 'react'
import {
  createPost,
  followUser,
  getFeed,
  getMe,
  listFollowers,
  listPosts,
  listUsers,
  requestUploadUrl,
  unfollowUser,
  uploadFileToPresignedUrl,
  UnauthorizedError,
  type Post,
  type User,
} from './api'
import { completeLoginIfCallback, getAccessToken, login, logout, onSessionExpired } from './auth'
import { getAvatarStyle, getInitials, getStageBackdrop } from './avatar'
import Notifications from './Notifications'
import { timeAgo } from './time'

const MAX_CAPTION = 2200
const MAX_PHOTO_BYTES = 5 * 1024 * 1024
const ALLOWED_PHOTO_TYPES = new Set(['image/jpeg', 'image/png', 'image/webp'])
const MAX_VISIBLE_DOTS = 7

function formatFrameIndex(index: number, total: number): string {
  const pad = Math.max(2, String(total).length)
  return `${String(index + 1).padStart(pad, '0')} / ${String(total).padStart(pad, '0')}`
}

type FeedTab = 'all' | 'home' | 'notifications'

function BrandMark() {
  return (
    <svg width="20" height="20" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <rect x="4" y="2.5" width="16" height="19" rx="3.5" stroke="currentColor" strokeWidth="1.75" />
      <circle cx="12" cy="12" r="3.75" stroke="currentColor" strokeWidth="1.75" />
      <circle cx="16.5" cy="6.5" r="1" fill="currentColor" />
    </svg>
  )
}

function GuestUserIcon() {
  return (
    <svg width="16" height="16" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="12" cy="8.5" r="3.5" stroke="currentColor" strokeWidth="1.75" />
      <path d="M5 19.5c.9-3.4 3.5-5 7-5s6.1 1.6 7 5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
    </svg>
  )
}

function StreamIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <rect x="4" y="4" width="16" height="7" rx="2" stroke="currentColor" strokeWidth="1.75" />
      <rect x="4" y="13" width="16" height="7" rx="2" stroke="currentColor" strokeWidth="1.75" />
    </svg>
  )
}

function HomeIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M4 10.5 12 4l8 6.5V19a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 19v-8.5Z"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinejoin="round"
      />
      <path d="M9.5 20.5v-6h5v6" stroke="currentColor" strokeWidth="1.75" strokeLinejoin="round" />
    </svg>
  )
}

function BellIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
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

function FollowIcon({ active }: { active: boolean }) {
  if (active) {
    return (
      <svg width="19" height="19" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="9.5" cy="8" r="3.5" stroke="currentColor" strokeWidth="1.75" />
        <path d="M3.5 19c.6-3.2 2.9-4.8 6-4.8s5.4 1.6 6 4.8" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
        <path d="m16.5 11.5 2 2 3.5-4" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
      </svg>
    )
  }
  return (
    <svg width="19" height="19" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <circle cx="9.5" cy="8" r="3.5" stroke="currentColor" strokeWidth="1.75" />
      <path d="M3.5 19c.6-3.2 2.9-4.8 6-4.8s5.4 1.6 6 4.8" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
      <path d="M19 8.5v5M16.5 11h5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
    </svg>
  )
}

function ArrowUpIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path d="M12 18V6m0 0-5 5m5-5 5 5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

function ArrowDownIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path d="M12 6v12m0 0-5-5m5 5 5-5" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

function RefreshIcon() {
  return (
    <svg width="17" height="17" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path
        d="M20 11a8 8 0 1 0 2 5.3M20 4v7h-7"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  )
}

function CloseIcon() {
  return (
    <svg width="18" height="18" viewBox="0 0 24 24" fill="none" aria-hidden="true">
      <path d="M6 6l12 12M18 6 6 18" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" />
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

function PostImage({ thumbUrl, imageUrl, alt }: { thumbUrl?: string; imageUrl?: string; alt: string }) {
  const [failedThumb, setFailedThumb] = useState<string | null>(null)
  const [failedImage, setFailedImage] = useState<string | null>(null)
  const src = thumbUrl && failedThumb !== thumbUrl ? thumbUrl : (imageUrl ?? thumbUrl)
  if (!src || failedImage === src) return null

  return (
    <img
      className="stage-photo-img"
      src={src}
      alt={alt}
      onError={() => {
        if (thumbUrl && imageUrl && src === thumbUrl) {
          setFailedThumb(thumbUrl)
        } else {
          setFailedImage(src)
        }
      }}
    />
  )
}

export default function App() {
  const [users, setUsers] = useState<User[]>([])
  // Who is logged in, from GET /api/me; null for a guest. There is no way to switch users here:
  // to be someone else, log in as them (e.g. in another window).
  const [me, setMe] = useState<User | null>(null)
  const [sessionExpired, setSessionExpired] = useState(false)
  const currentUserId = me?.id ?? ''
  const [following, setFollowing] = useState<Record<string, boolean>>({})

  const [posts, setPosts] = useState<Post[]>([])
  const [homePosts, setHomePosts] = useState<Post[]>([])
  const [homeLoaded, setHomeLoaded] = useState(false)
  const [tab, setTab] = useState<FeedTab>('all')
  const [activeSlide, setActiveSlide] = useState(0)
  const [caption, setCaption] = useState('')
  const [photoFile, setPhotoFile] = useState<File | null>(null)
  const [photoPreviewUrl, setPhotoPreviewUrl] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [uploadingPhoto, setUploadingPhoto] = useState(false)
  const [composerError, setComposerError] = useState<string | null>(null)
  const [profileError, setProfileError] = useState<string | null>(null)
  const [publishedNote, setPublishedNote] = useState<string | null>(null)
  const [drawerOpen, setDrawerOpen] = useState(false)

  const streamRef = useRef<HTMLUListElement | null>(null)
  const slideRefs = useRef<(HTMLLIElement | null)[]>([])
  const captionInputRef = useRef<HTMLTextAreaElement | null>(null)
  const photoInputRef = useRef<HTMLInputElement | null>(null)
  const loginButtonRef = useRef<HTMLButtonElement | null>(null)

  useEffect(() => {
    return () => {
      if (photoPreviewUrl) {
        URL.revokeObjectURL(photoPreviewUrl)
      }
    }
  }, [photoPreviewUrl])

  const usersById = useMemo(() => {
    const map: Record<string, User> = {}
    for (const u of users) {
      map[u.id] = u
    }
    if (me) map[me.id] = me
    return map
  }, [users, me])

  // After the login redirect: finish logging in, then load (or create) your profile.
  useEffect(() => {
    let cancelled = false
    ;(async () => {
      try {
        await completeLoginIfCallback()
        const token = await getAccessToken()
        if (!token || cancelled) return
        const profile = await getMe(token)
        if (!cancelled) {
          setMe(profile)
          setUsers((prev) => (prev.some((u) => u.id === profile.id) ? prev : [...prev, profile]))
        }
      } catch (err) {
        if (cancelled) return
        if (err instanceof UnauthorizedError) setSessionExpired(true)
        else setProfileError((err as Error).message)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [])

  useEffect(() => onSessionExpired(() => setSessionExpired(true)), [])

  // Runs fn with a fresh access token. A missing or rejected token marks the session as expired.
  const withToken = useCallback(async <T,>(fn: (token: string) => Promise<T>): Promise<T> => {
    const token = await getAccessToken()
    if (!token) {
      setSessionExpired(true)
      throw new UnauthorizedError()
    }
    try {
      return await fn(token)
    } catch (err) {
      if (err instanceof UnauthorizedError) setSessionExpired(true)
      throw err
    }
  }, [])

  // People sign up in other windows, so the list is reloaded when something names a stranger.
  const refreshUsers = useCallback(() => {
    listUsers()
      .then(setUsers)
      .catch(() => {
        // Keep All Posts functional if profiles are not yet loaded.
      })
  }, [])

  const loadAllPosts = useCallback(async () => {
    try {
      setComposerError(null)
      const list = await listPosts()
      setPosts(list)
      refreshUsers()
      setActiveSlide(0)
      if (streamRef.current && typeof streamRef.current.scrollTo === 'function') {
        streamRef.current.scrollTo({ top: 0, behavior: 'auto' })
      }
    } catch (err) {
      setComposerError((err as Error).message)
    }
  }, [refreshUsers])

  useEffect(() => {
    if (tab !== 'all') {
      return
    }
    let cancelled = false
    listPosts()
      .then((list) => {
        if (!cancelled) {
          setPosts(list)
        }
      })
      .catch((e: Error) => {
        if (!cancelled) setComposerError(e.message)
      })
    refreshUsers()
    return () => {
      cancelled = true
    }
  }, [tab, refreshUsers])

  // Sync which profiles the active user follows whenever the active user or list changes.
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
      setHomeLoaded(false)
      return
    }
    try {
      setComposerError(null)
      const list = await withToken(getFeed)
      setHomePosts(list)
      setHomeLoaded(true)
      setActiveSlide(0)
      if (streamRef.current && typeof streamRef.current.scrollTo === 'function') {
        streamRef.current.scrollTo({ top: 0, behavior: 'auto' })
      }
    } catch (err) {
      if (!(err instanceof UnauthorizedError)) setComposerError((err as Error).message)
    }
  }, [withToken])

  useEffect(() => {
    if (tab !== 'home' || !currentUserId) {
      return
    }
    let cancelled = false
    ;(async () => {
      try {
        const list = await withToken(getFeed)
        if (cancelled) return
        setHomePosts(list)
        setHomeLoaded(true)
        setActiveSlide(0)
        if (streamRef.current && typeof streamRef.current.scrollTo === 'function') {
          streamRef.current.scrollTo({ top: 0, behavior: 'auto' })
        }
      } catch (err) {
        if (!cancelled && !(err instanceof UnauthorizedError)) setComposerError((err as Error).message)
      }
    })()
    return () => {
      cancelled = true
    }
  }, [tab, currentUserId, withToken])

  const activeUser = me ?? undefined
  const displayedPosts = tab === 'all' ? posts : tab === 'home' ? (currentUserId ? homePosts : []) : []
  const clampedSlide = displayedPosts.length === 0 ? 0 : Math.min(activeSlide, displayedPosts.length - 1)
  const otherUsers = users.filter((u) => u.id !== currentUserId)
  const nearLimit = caption.length >= 1900

  const scrollToSlide = useCallback(
    (index: number) => {
      const clamped = Math.max(0, Math.min(index, Math.max(0, displayedPosts.length - 1)))
      setActiveSlide(clamped)
      const el = slideRefs.current[clamped]
      if (el && typeof el.scrollIntoView === 'function') {
        el.scrollIntoView({ behavior: 'smooth', block: 'start' })
      }
    },
    [displayedPosts.length],
  )

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent) {
      if (e.key === 'Escape' && drawerOpen) {
        e.preventDefault()
        setDrawerOpen(false)
        return
      }
      if (drawerOpen || displayedPosts.length === 0) return
      const tag = (e.target as HTMLElement | null)?.tagName
      if (tag === 'TEXTAREA' || tag === 'INPUT' || tag === 'SELECT') return
      if (e.key === 'ArrowDown') {
        e.preventDefault()
        scrollToSlide(clampedSlide + 1)
      } else if (e.key === 'ArrowUp') {
        e.preventDefault()
        scrollToSlide(clampedSlide - 1)
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [clampedSlide, displayedPosts.length, drawerOpen, scrollToSlide])

  function onStreamScroll(e: UIEvent<HTMLUListElement>) {
    const el = e.currentTarget
    if (el.clientHeight <= 0) return
    const nextIdx = Math.round(el.scrollTop / el.clientHeight)
    const clamped = Math.max(0, Math.min(nextIdx, Math.max(0, displayedPosts.length - 1)))
    if (clamped !== activeSlide) {
      setActiveSlide(clamped)
    }
  }

  // Opens the profile panel with a message and puts focus on its Log in button.
  function promptLogin(promptMessage?: string) {
    if (promptMessage) {
      setProfileError(promptMessage)
    }
    setDrawerOpen(true)
    window.setTimeout(() => {
      loginButtonRef.current?.focus()
    }, 60)
  }

  function startLogin() {
    login().catch((err: Error) => setProfileError(err.message))
  }

  function onLogout() {
    logout().catch((err: Error) => setProfileError(err.message))
  }

  async function onToggleFollow(targetId: string) {
    if (!currentUserId) {
      promptLogin('Log in to follow people.')
      return
    }
    setProfileError(null)
    const currentlyFollowing = Boolean(following[targetId])
    try {
      await withToken((token) =>
        currentlyFollowing ? unfollowUser(targetId, token) : followUser(targetId, token),
      )
      setFollowing((prev) => ({ ...prev, [targetId]: !currentlyFollowing }))
    } catch (err) {
      if (!(err instanceof UnauthorizedError)) setProfileError((err as Error).message)
    }
  }

  function clearPhoto() {
    setPhotoFile(null)
    setPhotoPreviewUrl(null)
    if (photoInputRef.current) {
      photoInputRef.current.value = ''
    }
  }

  function onPhotoChange(e: ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0]
    if (!file) return
    setComposerError(null)
    if (publishedNote) setPublishedNote(null)
    if (!ALLOWED_PHOTO_TYPES.has(file.type)) {
      setComposerError('Photo must be JPEG, PNG, or WebP')
      e.target.value = ''
      return
    }
    if (file.size <= 0 || file.size > MAX_PHOTO_BYTES) {
      setComposerError('Photo must be at most 5 MB')
      e.target.value = ''
      return
    }
    setPhotoFile(file)
    setPhotoPreviewUrl(URL.createObjectURL(file))
  }

  async function onSubmitPost(e: FormEvent) {
    e.preventDefault()
    if (!currentUserId) {
      startLogin()
      return
    }
    const trimmedCaption = caption.trim()
    if (!trimmedCaption) {
      setComposerError('caption is required')
      return
    }
    setSubmitting(true)
    setComposerError(null)
    setPublishedNote(null)
    try {
      let mediaKey: string | undefined
      if (photoFile) {
        setUploadingPhoto(true)
        const signed = await withToken((token) => requestUploadUrl(photoFile.type, photoFile.size, token))
        await uploadFileToPresignedUrl(signed.upload_url, photoFile)
        mediaKey = signed.media_key
        setUploadingPhoto(false)
      }
      const post = await withToken((token) => createPost(trimmedCaption, token, mediaKey))
      setPosts((prev) => [post, ...prev])
      setActiveSlide(0)
      if (streamRef.current && typeof streamRef.current.scrollTo === 'function') {
        streamRef.current.scrollTo({ top: 0, behavior: 'auto' })
      }
      setCaption('')
      clearPhoto()
      setPublishedNote('Published')
      if (tab === 'home' && currentUserId) {
        await loadHomeFeed(currentUserId)
      }
    } catch (err) {
      if (!(err instanceof UnauthorizedError)) setComposerError((err as Error).message)
    } finally {
      setUploadingPhoto(false)
      setSubmitting(false)
    }
  }

  const dotStart = Math.max(
    0,
    Math.min(clampedSlide - Math.floor(MAX_VISIBLE_DOTS / 2), displayedPosts.length - MAX_VISIBLE_DOTS),
  )
  const visibleDotPosts = displayedPosts.slice(dotStart, dotStart + MAX_VISIBLE_DOTS)

  return (
    <div className="shell">
      <nav className="nav-rail" aria-label="Primary navigation">
        <div className="nav-brand">
          <span className="brand-mark">
            <BrandMark />
          </span>
          <h1>Snapshot</h1>
        </div>

        <div className="nav-tabs" role="tablist" aria-label="Feed streams">
          <button
            type="button"
            role="tab"
            aria-selected={tab === 'all'}
            className={tab === 'all' ? 'nav-tab nav-tab-active' : 'nav-tab'}
            onClick={() => {
              if (tab === 'all') {
                void loadAllPosts()
              } else {
                setTab('all')
                setActiveSlide(0)
              }
            }}
          >
            <StreamIcon />
            <span>All Posts</span>
            <span className="nav-count mono" aria-hidden="true">
              {posts.length}
            </span>
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === 'home'}
            className={tab === 'home' ? 'nav-tab nav-tab-active' : 'nav-tab'}
            onClick={() => {
              if (tab === 'home' && currentUserId) {
                void loadHomeFeed(currentUserId)
              } else {
                setTab('home')
                setActiveSlide(0)
              }
            }}
          >
            <HomeIcon />
            <span>Home Feed</span>
            {currentUserId && homeLoaded && (
              <span className="nav-count mono" aria-hidden="true">
                {homePosts.length}
              </span>
            )}
          </button>
          <button
            type="button"
            role="tab"
            aria-selected={tab === 'notifications'}
            className={tab === 'notifications' ? 'nav-tab nav-tab-active' : 'nav-tab'}
            onClick={() => {
              setTab('notifications')
              setActiveSlide(0)
            }}
          >
            <BellIcon />
            <span>Notifications</span>
          </button>
        </div>

        <div className="nav-footer">
          {activeUser ? (
            <div className="active-user-pill">
              <Avatar seed={activeUser.id} label={activeUser.display_name || activeUser.username} size="sm" />
              <div className="active-user-text">
                <span className="active-user-name">{activeUser.display_name}</span>
                <span className="mono active-user-handle">@{activeUser.username}</span>
              </div>
            </div>
          ) : (
            <div className="active-user-pill">
              <span className="avatar avatar-sm avatar-guest" aria-hidden="true">
                <GuestUserIcon />
              </span>
              <div className="active-user-text">
                <span className="active-user-name">Guest</span>
                <span className="mono active-user-handle">Browse only</span>
              </div>
            </div>
          )}

          <button
            type="button"
            className="mobile-drawer-btn"
            aria-label={drawerOpen ? 'Close profiles' : 'Open profiles and people'}
            aria-expanded={drawerOpen}
            onClick={() => setDrawerOpen((prev) => !prev)}
          >
            {activeUser ? (
              <>
                <Avatar seed={activeUser.id} label={activeUser.display_name || activeUser.username} size="sm" />
                <span className="mono mobile-handle">@{activeUser.username}</span>
              </>
            ) : (
              <>
                <GuestUserIcon />
                <span className="mono mobile-handle">Guest</span>
              </>
            )}
          </button>
        </div>
      </nav>

      <main className="stage-column">
        {tab === 'notifications' ? (
          <Notifications
            key={currentUserId}
            userId={currentUserId}
            users={users}
            getToken={getAccessToken}
            onLogin={startLogin}
            onUnknownActors={refreshUsers}
          />
        ) : tab === 'home' && !currentUserId ? (
          <div className="stage-empty-wrap">
            <div className="stage-card stage-empty">
              <span className="empty-icon">
                <HomeIcon />
              </span>
              <h2>Your personal Home Feed</h2>
              <p className="muted">
                Log in to follow people and see their moments here.
              </p>
              <div className="empty-actions">
                <button type="button" className="btn-primary" onClick={startLogin}>
                  Log in
                </button>
                <button type="button" className="btn-secondary" onClick={() => setTab('all')}>
                  Browse All Posts
                </button>
              </div>
            </div>
          </div>
        ) : displayedPosts.length === 0 ? (
          <div className="stage-empty-wrap">
            <div className="stage-card stage-empty">
              <span className="empty-icon">
                <BrandMark />
              </span>
              <h2>{tab === 'home' ? 'Your Home Feed is quiet' : 'No moments shared yet'}</h2>
              <p className="muted">
                {tab === 'home'
                  ? 'Follow people in your circle and have them share a moment to see it here.'
                  : currentUserId
                    ? 'Write a note in the composer to publish the first frame.'
                    : 'Log in to publish the first frame.'}
              </p>
              <div className="empty-actions">
                {tab === 'home' ? (
                  <>
                    <button type="button" className="btn-secondary" onClick={() => setTab('all')}>
                      Browse All Posts
                    </button>
                    <button
                      type="button"
                      className="btn-secondary"
                      onClick={() => void loadHomeFeed(currentUserId)}
                    >
                      Refresh
                    </button>
                  </>
                ) : currentUserId ? (
                  <>
                    <button
                      type="button"
                      className="btn-primary"
                      onClick={() => captionInputRef.current?.focus()}
                    >
                      Share a moment
                    </button>
                    <button type="button" className="btn-secondary" onClick={() => void loadAllPosts()}>
                      Refresh
                    </button>
                  </>
                ) : (
                  <>
                    <button type="button" className="btn-primary" onClick={startLogin}>
                      Log in
                    </button>
                    <button type="button" className="btn-secondary" onClick={() => void loadAllPosts()}>
                      Refresh
                    </button>
                  </>
                )}
              </div>
            </div>
          </div>
        ) : (
          <ul
            ref={streamRef}
            className="stage-stream"
            aria-label={tab === 'home' ? 'Home Feed' : 'All Posts'}
            onScroll={onStreamScroll}
          >
            {displayedPosts.map((post, idx) => {
              const isActive = idx === clampedSlide
              const author = post.author_id ? usersById[post.author_id] : undefined
              const authorHandle = author
                ? `@${author.username}`
                : post.author_id
                  ? `@${post.author_id}`
                  : 'guest'
              const authorTitle = author ? author.display_name : authorHandle
              const isShort = post.caption.length <= 160
              const hasAuthor = Boolean(post.author_id) && post.author_id !== currentUserId
              const isFollowingAuthor = post.author_id ? Boolean(following[post.author_id]) : false
              const frameLabel = formatFrameIndex(idx, displayedPosts.length)

              return (
                <li
                  key={post.id}
                  ref={(el) => {
                    slideRefs.current[idx] = el
                  }}
                  className={isActive ? 'stage-slide stage-slide-active' : 'stage-slide'}
                >
                  <div className="stage-frame-group">
                    <article
                      className={post.thumb_url || post.image_url ? 'stage-card stage-card-photo' : 'stage-card'}
                      style={
                        post.thumb_url || post.image_url
                          ? undefined
                          : { backgroundImage: getStageBackdrop(post.author_id || post.id) }
                      }
                    >
                      {(post.thumb_url || post.image_url) && (
                        <PostImage
                          key={post.id}
                          thumbUrl={post.thumb_url}
                          imageUrl={post.image_url}
                          alt={post.caption || 'Snapshot photo'}
                        />
                      )}
                      <header className="stage-top">
                        <span className="frame-index mono">{frameLabel}</span>
                        <time className="stage-time mono" dateTime={post.created_at}>
                          {timeAgo(post.created_at)}
                        </time>
                      </header>

                      <div className={isShort ? 'stage-body stage-body-lead' : 'stage-body'}>
                        <p className={isShort ? 'post-caption post-caption-lead' : 'post-caption'}>
                          {post.caption}
                        </p>
                      </div>

                      <footer className="stage-scrim">
                        <div className="stage-author">
                          <Avatar
                            seed={post.author_id || post.id}
                            label={author ? author.display_name || author.username : 'GU'}
                          />
                          <div className="stage-author-text">
                            <div className="stage-author-line">
                              <span className="stage-author-name">{authorTitle}</span>
                              {isFollowingAuthor && <span className="following-chip">Following</span>}
                            </div>
                            <span className="mono stage-author-handle">{authorHandle}</span>
                          </div>
                        </div>

                        {displayedPosts.length > 1 && (
                          <div className="stage-dots" aria-label="Moment index">
                            {visibleDotPosts.map((dotPost, offset) => {
                              const targetIdx = dotStart + offset
                              return (
                                <button
                                  key={dotPost.id}
                                  type="button"
                                  className={
                                    targetIdx === clampedSlide ? 'stage-dot stage-dot-active' : 'stage-dot'
                                  }
                                  aria-label={`View moment ${targetIdx + 1}`}
                                  onClick={() => scrollToSlide(targetIdx)}
                                />
                              )
                            })}
                          </div>
                        )}
                      </footer>
                    </article>

                    <div className="action-rail" aria-label="Moment actions">
                      {hasAuthor && post.author_id && (
                        <button
                          type="button"
                          className={
                            isFollowingAuthor
                              ? 'rail-btn rail-btn-following'
                              : 'rail-btn rail-btn-accent'
                          }
                          aria-label={isFollowingAuthor ? `Unfollow ${authorHandle}` : `Follow ${authorHandle}`}
                          title={
                            currentUserId
                              ? isFollowingAuthor
                                ? `Unfollow ${authorHandle}`
                                : `Follow ${authorHandle}`
                              : `Log in to follow ${authorHandle}`
                          }
                          onClick={() => void onToggleFollow(post.author_id!)}
                        >
                          <FollowIcon active={isFollowingAuthor} />
                        </button>
                      )}

                      <button
                        type="button"
                        className="rail-btn"
                        disabled={idx === 0}
                        aria-label="Previous moment"
                        title="Previous moment"
                        onClick={() => scrollToSlide(idx - 1)}
                      >
                        <ArrowUpIcon />
                      </button>

                      <button
                        type="button"
                        className="rail-btn"
                        disabled={idx === displayedPosts.length - 1}
                        aria-label="Next moment"
                        title="Next moment"
                        onClick={() => scrollToSlide(idx + 1)}
                      >
                        <ArrowDownIcon />
                      </button>

                      {(tab === 'all' || (tab === 'home' && currentUserId)) && (
                        <button
                          type="button"
                          className="rail-btn"
                          aria-label="Refresh"
                          title={tab === 'home' ? 'Refresh Home Feed' : 'Refresh All Posts'}
                          onClick={() => void (tab === 'home' ? loadHomeFeed(currentUserId) : loadAllPosts())}
                        >
                          <RefreshIcon />
                        </button>
                      )}
                    </div>
                  </div>
                </li>
              )
            })}
          </ul>
        )}
      </main>

      <form className="composer-card" onSubmit={onSubmitPost}>
        <div className="section-head composer-head">
          <h2>New moment</h2>
          <span className={nearLimit ? 'mono counter counter-warn' : 'mono counter'}>
            {caption.length} / {MAX_CAPTION}
          </span>
        </div>

        <label htmlFor="caption" className="sr-only">
          Caption
        </label>
        <div className="composer-row">
          <textarea
            ref={captionInputRef}
            id="caption"
            value={caption}
            onChange={(e) => {
              setCaption(e.target.value)
              if (composerError) setComposerError(null)
              if (publishedNote) setPublishedNote(null)
            }}
            maxLength={MAX_CAPTION}
            rows={3}
            placeholder={
              activeUser
                ? `Share as @${activeUser.username}...`
                : 'Log in to share a moment...'
            }
          />
          {photoPreviewUrl && (
            <div className="composer-photo-preview">
              <img src={photoPreviewUrl} alt="Selected photo preview" />
              <button type="button" className="btn-secondary btn-sm" onClick={clearPhoto} disabled={submitting}>
                Remove photo
              </button>
            </div>
          )}
          <span className="muted small-label composer-meta">
            {activeUser ? `Posting as @${activeUser.username}` : 'Browsing as Guest'}
          </span>
          <div className="composer-bar">
            {activeUser && (
              <div className="composer-photo-row">
                <label htmlFor="photo-upload" className="btn-secondary btn-sm photo-picker-btn">
                  {photoFile ? 'Change photo' : 'Add photo'}
                </label>
                <input
                  ref={photoInputRef}
                  id="photo-upload"
                  type="file"
                  accept="image/jpeg,image/png,image/webp"
                  aria-label="Attach photo"
                  className="sr-only"
                  onChange={onPhotoChange}
                  disabled={submitting}
                />
              </div>
            )}
            <button type="submit" className="btn-primary composer-submit" disabled={submitting}>
              {!activeUser ? 'Log in to post' : uploadingPhoto ? 'Uploading photo...' : submitting ? 'Posting...' : 'Post'}
            </button>
          </div>
        </div>

        {sessionExpired && (
          <div className="banner banner-error banner-action" role="alert">
            <span>Session expired, log in again</span>
            <button type="button" className="btn-secondary btn-sm" onClick={startLogin}>
              Log in
            </button>
          </div>
        )}
        {composerError && (
          <div className="banner banner-error" role="alert">
            {composerError}
          </div>
        )}
        {publishedNote && !composerError && (
          <div className="banner banner-ok" role="status">
            {publishedNote}
          </div>
        )}
      </form>

      {drawerOpen && (
        <div
          className="drawer-backdrop"
          aria-hidden="true"
          onClick={() => setDrawerOpen(false)}
        />
      )}

      <aside className={drawerOpen ? 'utility-panel utility-panel-open' : 'utility-panel'}>
        <div className="utility-mobile-head">
          <h2>Profiles &amp; People</h2>
          <button
            type="button"
            className="icon-close-btn"
            aria-label="Close profiles"
            onClick={() => setDrawerOpen(false)}
          >
            <CloseIcon />
          </button>
        </div>

        <section className="utility-section" aria-label="Users">
          <div className="section-head">
            <h2>Profile</h2>
          </div>

          {activeUser ? (
            <div className="signed-in">
              <div className="person-info">
                <Avatar seed={activeUser.id} label={activeUser.display_name || activeUser.username} size="sm" />
                <div className="person-names">
                  <span className="person-display">{activeUser.display_name}</span>
                  <span className="mono person-handle">Signed in as @{activeUser.username}</span>
                </div>
              </div>
              <button type="button" className="btn-secondary btn-sm" onClick={onLogout}>
                Log out
              </button>
            </div>
          ) : (
            <div className="signed-out">
              <p className="muted small-note">
                Log in to post, follow people and see your Home Feed. New here? You can sign up on the
                login page.
              </p>
              <button ref={loginButtonRef} type="button" className="btn-primary btn-full" onClick={startLogin}>
                Log in
              </button>
            </div>
          )}

          {profileError && (
            <div className="banner banner-error" role="status">
              {profileError}
            </div>
          )}
        </section>

        <div className="utility-divider" />

        <section className="utility-section people-section" aria-label="People">
          <div className="section-head">
            <h2>People</h2>
            <span className="mono muted">{currentUserId ? otherUsers.length : users.length}</span>
          </div>

          {!currentUserId ? (
            <p className="muted small-note">
              Log in to follow people.
            </p>
          ) : otherUsers.length === 0 ? (
            <p className="muted small-note">
              Nobody else has joined yet.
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
                      className={isFollowing ? 'btn-following btn-sm' : 'btn-primary btn-sm'}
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
  )
}
