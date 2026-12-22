import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, test, vi } from 'vitest'
import App from './App'
import { getAccessToken, login, logout } from './auth'
import { timeAgo } from './time'

// The login library is replaced by a stub: each test says whether someone is logged in.
const authState = vi.hoisted(() => ({ token: null as string | null }))
vi.mock('./auth', () => ({
  login: vi.fn(async () => {}),
  logout: vi.fn(async () => {}),
  completeLoginIfCallback: vi.fn(async () => {}),
  getAccessToken: vi.fn(async () => authState.token),
  onSessionExpired: vi.fn(() => () => {}),
}))

beforeEach(() => {
  authState.token = null
  vi.mocked(login).mockClear()
  vi.mocked(logout).mockClear()
  vi.mocked(getAccessToken).mockClear()
  if (typeof URL.createObjectURL !== 'function') {
    URL.createObjectURL = vi.fn(() => 'blob:mock-preview')
  }
  if (typeof URL.revokeObjectURL !== 'function') {
    URL.revokeObjectURL = vi.fn()
  }
})

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function authHeader(init?: RequestInit): string | null {
  return new Headers(init?.headers).get('Authorization')
}

const now = new Date().toISOString()
const alice = { id: 'u-alice', username: 'alice', display_name: 'alice', created_at: now }
const bob = { id: 'u-bob', username: 'bob', display_name: 'bob', created_at: now }

type Route = (url: string, init?: RequestInit) => Response | undefined

// mockApi answers the public reads and /api/me, then asks `extra` for everything else.
function mockApi(opts: { me?: typeof alice; users?: (typeof alice)[]; posts?: unknown[]; extra?: Route } = {}) {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    const hit = opts.extra?.(url, init)
    if (hit) return hit
    if (url === '/api/me') {
      return opts.me && authHeader(init) ? jsonResponse(200, opts.me) : jsonResponse(401, { error: 'unauthorized' })
    }
    if (url === '/api/users' && !init?.method) return jsonResponse(200, { users: opts.users ?? [] })
    if (url === '/api/posts' && !init?.method) return jsonResponse(200, { posts: opts.posts ?? [] })
    if (url.endsWith('/followers')) return jsonResponse(200, { follower_ids: [] })
    return jsonResponse(404, { error: 'not found' })
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

test('renders posts returned by the API, newest first', async () => {
  mockApi({
    posts: [
      { id: '2', caption: 'newer', created_at: now },
      { id: '1', caption: 'older', created_at: now },
    ],
  })
  render(<App />)

  const items = await screen.findAllByRole('listitem')
  expect(items.map((li) => li.querySelector('.post-caption')?.textContent)).toEqual(['newer', 'older'])
  expect(items[0]).toHaveTextContent('01 / 02')
})

test('logged out: browse posts and profiles, log in to do anything else', async () => {
  const fetchMock = mockApi({ users: [alice], posts: [{ id: 'p-1', caption: 'public post', created_at: now }] })
  render(<App />)

  await screen.findByText('public post')
  expect(screen.queryByLabelText('Acting as')).not.toBeInTheDocument()
  expect(screen.queryByLabelText('Username')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Create profile' })).not.toBeInTheDocument()
  expect(fetchMock.mock.calls.some(([url]) => url === '/api/me')).toBe(false)

  await userEvent.click(screen.getByRole('tab', { name: 'Home Feed' }))
  const loginButtons = await screen.findAllByRole('button', { name: 'Log in' })
  await userEvent.click(loginButtons[0])
  expect(login).toHaveBeenCalledTimes(1)
})

test('logged in: loads the profile once with the token and shows who you are', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({ me: alice, users: [] })
  render(<App />)

  expect(await screen.findByText('Signed in as @alice')).toBeInTheDocument()
  const meCalls = fetchMock.mock.calls.filter(([url]) => url === '/api/me')
  expect(meCalls).toHaveLength(1)
  expect(authHeader(meCalls[0][1])).toBe('Bearer tok-alice')
})

test('posting sends the token and no author_id', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({
    me: alice,
    posts: [{ id: '1', caption: 'existing', created_at: now }],
    extra: (url, init) =>
      url === '/api/posts' && init?.method === 'POST'
        ? jsonResponse(201, { id: '3', author_id: 'u-alice', caption: 'brand new', created_at: now })
        : undefined,
  })
  render(<App />)
  await screen.findByText('Posting as @alice')

  await userEvent.type(screen.getByLabelText('Caption'), 'brand new')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  await screen.findByText('brand new')
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('brand new')
  expect(screen.getByLabelText('Caption')).toHaveValue('')
  const post = fetchMock.mock.calls.find(([url, init]) => url === '/api/posts' && init?.method === 'POST')!
  expect(authHeader(post[1])).toBe('Bearer tok-alice')
  expect(JSON.parse(String(post[1]!.body))).toEqual({ caption: 'brand new' })
  expect(fetchMock.mock.calls.filter(([url]) => url.includes('/fanout'))).toEqual([])
})

test('shows the API error message when creating a post fails', async () => {
  authState.token = 'tok-alice'
  mockApi({
    me: alice,
    extra: (url, init) =>
      url === '/api/posts' && init?.method === 'POST' ? jsonResponse(400, { error: 'caption is required' }) : undefined,
  })
  render(<App />)
  await screen.findByText('Posting as @alice')

  await userEvent.type(screen.getByLabelText('Caption'), 'x')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  expect(await screen.findByRole('alert')).toHaveTextContent('caption is required')
})

test('logged out: Post asks you to log in instead of posting', async () => {
  const fetchMock = mockApi()
  render(<App />)

  await userEvent.type(screen.getByLabelText('Caption'), 'hello')
  await userEvent.click(screen.getByRole('button', { name: 'Log in to post' }))
  expect(login).toHaveBeenCalledTimes(1)
  expect(fetchMock.mock.calls.some(([url, init]) => url === '/api/posts' && init?.method === 'POST')).toBe(false)
})

test('follows another person with the token, then loads Home Feed', async () => {
  authState.token = 'tok-bob'
  const fetchMock = mockApi({
    me: bob,
    users: [alice, bob],
    extra: (url, init) => {
      if (url === '/api/users/u-alice/follow' && init?.method === 'POST') return new Response(null, { status: 204 })
      if (url === '/api/feed' && authHeader(init) === 'Bearer tok-bob') {
        return jsonResponse(200, {
          posts: [{ id: 'p-1', author_id: 'u-alice', caption: 'from alice', created_at: now }],
        })
      }
      return undefined
    },
  })
  render(<App />)

  const followBtn = await screen.findByRole('button', { name: 'Follow' })
  await userEvent.click(followBtn)
  await screen.findByRole('button', { name: 'Unfollow' })
  const follow = fetchMock.mock.calls.find(([url]) => url === '/api/users/u-alice/follow')!
  expect(authHeader(follow[1])).toBe('Bearer tok-bob')
  expect(follow[1]?.body ?? null).toBeNull()

  await userEvent.click(screen.getByRole('tab', { name: 'Home Feed' }))
  await screen.findByText('from alice')
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('@alice')
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('Following')
  expect(fetchMock.mock.calls.some(([url]) => String(url).includes('user_id'))).toBe(false)
})

test('allows quick-following a post author from the action rail', async () => {
  authState.token = 'tok-bob'
  mockApi({
    me: bob,
    users: [alice, bob],
    posts: [{ id: 'p-1', author_id: 'u-alice', caption: 'sunset walk', created_at: now }],
    extra: (url, init) =>
      url === '/api/users/u-alice/follow' && init?.method === 'POST' ? new Response(null, { status: 204 }) : undefined,
  })
  render(<App />)
  await screen.findByText('Signed in as @bob')

  await userEvent.click(await screen.findByRole('button', { name: 'Follow @alice' }))
  expect(await screen.findByRole('button', { name: 'Unfollow @alice' })).toBeInTheDocument()
})

test('a 401 from the API says the session expired', async () => {
  authState.token = 'tok-alice'
  mockApi({
    me: alice,
    extra: (url, init) =>
      url === '/api/posts' && init?.method === 'POST' ? jsonResponse(401, { error: 'unauthorized' }) : undefined,
  })
  render(<App />)
  await screen.findByText('Posting as @alice')

  await userEvent.type(screen.getByLabelText('Caption'), 'late')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  expect(await screen.findByText('Session expired, log in again')).toBeInTheDocument()
})

test('Log out calls logout()', async () => {
  authState.token = 'tok-alice'
  mockApi({ me: alice })
  render(<App />)
  await screen.findByText('Signed in as @alice')

  await userEvent.click(screen.getByRole('button', { name: 'Log out' }))
  await waitFor(() => expect(logout).toHaveBeenCalledTimes(1))
})

test('opens the Notifications tab with your own inbox', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({
    me: alice,
    users: [alice, bob],
    posts: [{ id: 'p-1', caption: 'visible on all posts', created_at: now }],
    extra: (url, init) =>
      url === '/api/notifications' && authHeader(init) === 'Bearer tok-alice'
        ? jsonResponse(200, {
            notifications: [{ id: 'n-1', type: 'user.followed', actor_id: 'u-bob', created_at: now }],
          })
        : undefined,
  })
  render(<App />)
  await screen.findByText('visible on all posts')
  await screen.findByText('Signed in as @alice')

  const notifTab = screen.getByRole('tab', { name: 'Notifications' })
  await userEvent.click(notifTab)

  expect(notifTab).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByText('bob followed you')).toBeInTheDocument()
  expect(screen.queryByText('visible on all posts')).not.toBeInTheDocument()
  expect(fetchMock.mock.calls.some(([url]) => String(url).includes('user_id'))).toBe(false)

  await userEvent.click(screen.getByRole('tab', { name: /All Posts/ }))
  expect(await screen.findByText('visible on all posts')).toBeInTheDocument()
})

test('All Posts refreshes when clicking the Refresh button', async () => {
  let posts = [{ id: 'p-1', author_id: 'u-alice', caption: 'first post', created_at: now }]
  mockApi({
    users: [alice, bob],
    extra: (url, init) => (url === '/api/posts' && !init?.method ? jsonResponse(200, { posts }) : undefined),
  })
  render(<App />)
  await screen.findByText('first post')

  posts = [{ id: 'p-2', author_id: 'u-bob', caption: 'brand new post', created_at: now }, ...posts]
  await userEvent.click(screen.getByRole('button', { name: 'Refresh' }))
  expect(await screen.findByText('brand new post')).toBeInTheDocument()
})

test('All Posts refetches when returning from another tab', async () => {
  let posts = [{ id: 'p-1', caption: 'old post', created_at: now }]
  mockApi({
    extra: (url, init) => (url === '/api/posts' && !init?.method ? jsonResponse(200, { posts }) : undefined),
  })
  render(<App />)
  await screen.findByText('old post')

  await userEvent.click(screen.getByRole('tab', { name: 'Home Feed' }))
  posts = [{ id: 'p-2', caption: 'posted while away', created_at: now }, ...posts]
  await userEvent.click(screen.getByRole('tab', { name: /All Posts/ }))
  expect(await screen.findByText('posted while away')).toBeInTheDocument()
})

test('rejects disallowed photo type or oversized photo without calling upload-url', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({ me: alice })
  render(<App />)
  await screen.findByText('Posting as @alice')

  const input = screen.getByLabelText('Attach photo') as HTMLInputElement
  const badType = new File(['gif'], 'anim.gif', { type: 'image/gif' })
  fireEvent.change(input, { target: { files: [badType] } })
  expect(await screen.findByRole('alert')).toHaveTextContent(/JPEG, PNG, or WebP/i)

  const huge = new File([new Uint8Array(5 * 1024 * 1024 + 1)], 'huge.jpg', { type: 'image/jpeg' })
  fireEvent.change(input, { target: { files: [huge] } })
  expect(await screen.findByRole('alert')).toHaveTextContent(/5 MB/i)
  expect(fetchMock.mock.calls.some(([url]) => url === '/api/posts/upload-url')).toBe(false)
})

test('uploads photo via presigned URL and creates post with media_key', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({
    me: alice,
    extra: (url, init) => {
      if (url === '/api/posts/upload-url' && init?.method === 'POST') {
        return jsonResponse(200, {
          upload_url: 'https://s3.test/media/uploads/u-alice/p-9.jpg',
          media_key: 'media/uploads/u-alice/p-9.jpg',
        })
      }
      if (url === 'https://s3.test/media/uploads/u-alice/p-9.jpg' && init?.method === 'PUT') {
        return new Response(null, { status: 200 })
      }
      if (url === '/api/posts' && init?.method === 'POST') {
        return jsonResponse(201, {
          id: 'p-9',
          author_id: 'u-alice',
          caption: 'photo post',
          image_url: '/media/uploads/u-alice/p-9.jpg',
          thumb_url: '/media/thumbs/u-alice/p-9.jpg',
          created_at: now,
        })
      }
      return undefined
    },
  })
  render(<App />)
  await screen.findByText('Posting as @alice')

  const file = new File(['jpeg-bytes'], 'sunset.jpg', { type: 'image/jpeg' })
  await userEvent.upload(screen.getByLabelText('Attach photo'), file)
  expect(screen.getByAltText('Selected photo preview')).toBeInTheDocument()

  await userEvent.type(screen.getByLabelText('Caption'), 'photo post')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  const img = (await screen.findByAltText('photo post')) as HTMLImageElement
  expect(img).toHaveAttribute('src', '/media/thumbs/u-alice/p-9.jpg')
  expect(screen.queryByAltText('Selected photo preview')).not.toBeInTheDocument()

  const putCall = fetchMock.mock.calls.find(([url]) => url === 'https://s3.test/media/uploads/u-alice/p-9.jpg')!
  expect(new Headers(putCall[1]?.headers).get('Content-Type')).toBe('image/jpeg')
  const postCall = fetchMock.mock.calls.find(([url, init]) => url === '/api/posts' && init?.method === 'POST')!
  expect(JSON.parse(String(postCall[1]?.body))).toEqual({
    caption: 'photo post',
    media_key: 'media/uploads/u-alice/p-9.jpg',
  })
})

test('falls back once from thumb_url to image_url when thumbnail fails to load', async () => {
  mockApi({
    posts: [
      {
        id: 'p-1',
        caption: 'fresh photo',
        image_url: '/media/uploads/u1/p1.png',
        thumb_url: '/media/thumbs/u1/p1.jpg',
        created_at: now,
      },
    ],
  })
  render(<App />)
  const img = (await screen.findByAltText('fresh photo')) as HTMLImageElement
  expect(img).toHaveAttribute('src', '/media/thumbs/u1/p1.jpg')

  fireEvent.error(img)
  expect(img).toHaveAttribute('src', '/media/uploads/u1/p1.png')
})

test('validates non-empty caption before requesting upload-url for an attached photo', async () => {
  authState.token = 'tok-alice'
  const fetchMock = mockApi({ me: alice })
  render(<App />)
  await screen.findByText('Posting as @alice')

  const file = new File(['jpeg-bytes'], 'sunset.jpg', { type: 'image/jpeg' })
  await userEvent.upload(screen.getByLabelText('Attach photo'), file)
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  expect(await screen.findByRole('alert')).toHaveTextContent('caption is required')
  expect(fetchMock.mock.calls.some(([url]) => url === '/api/posts/upload-url')).toBe(false)
})

test('empty All Posts state shows appropriate actions for guest and signed-in users and supports Refresh', async () => {
  let posts: unknown[] = []
  mockApi({
    extra: (url, init) => (url === '/api/posts' && !init?.method ? jsonResponse(200, { posts }) : undefined),
  })
  const { unmount } = render(<App />)

  expect(await screen.findByText('Log in to publish the first frame.')).toBeInTheDocument()
  expect(screen.getAllByRole('button', { name: 'Log in' }).length).toBeGreaterThanOrEqual(1)

  posts = [{ id: 'p-1', author_id: 'u-alice', caption: 'first after seed', created_at: now }]
  await userEvent.click(screen.getByRole('button', { name: 'Refresh' }))
  expect(await screen.findByText('first after seed')).toBeInTheDocument()
  unmount()

  authState.token = 'tok-alice'
  posts = []
  mockApi({ me: alice })
  render(<App />)

  expect(await screen.findByText('Write a note in the composer to publish the first frame.')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Share a moment' })).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeInTheDocument()
})

test('editing caption clears a previous validation error', async () => {
  authState.token = 'tok-alice'
  mockApi({ me: alice })
  render(<App />)
  await screen.findByText('Posting as @alice')

  await userEvent.click(screen.getByRole('button', { name: 'Post' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('caption is required')

  await userEvent.type(screen.getByLabelText('Caption'), 'a')
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

test('logged out: photo picker is not shown in the composer', async () => {
  mockApi()
  render(<App />)

  await screen.findByText('Browsing as Guest')
  expect(screen.queryByLabelText('Attach photo')).not.toBeInTheDocument()
})

test('PostImage hides the broken img when both thumb_url and image_url fail', async () => {
  mockApi({
    posts: [
      {
        id: 'p-1',
        caption: 'broken photo',
        image_url: '/media/uploads/u1/p1.png',
        thumb_url: '/media/thumbs/u1/p1.jpg',
        created_at: now,
      },
    ],
  })
  render(<App />)
  const img = (await screen.findByAltText('broken photo')) as HTMLImageElement
  fireEvent.error(img)
  expect(img).toHaveAttribute('src', '/media/uploads/u1/p1.png')

  fireEvent.error(img)
  expect(screen.queryByAltText('broken photo')).not.toBeInTheDocument()
})

test('timeAgo handles invalid dates and clamps slight future clock skew', () => {
  expect(timeAgo('not-a-date')).toBe('')
  const futureIso = new Date(Date.now() + 5000).toISOString()
  const label = timeAgo(futureIso)
  expect(label).not.toMatch(/\bin\b/i)
})
