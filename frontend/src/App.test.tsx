import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import App from './App'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

const now = new Date().toISOString()

test('renders posts returned by the API, newest first', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/users') return jsonResponse(200, { users: [] })
      return jsonResponse(200, {
        posts: [
          { id: '2', caption: 'newer', created_at: now },
          { id: '1', caption: 'older', created_at: now },
        ],
      })
    }),
  )
  render(<App />)

  const items = await screen.findAllByRole('listitem')
  expect(items.map((li) => li.querySelector('.post-caption')?.textContent)).toEqual(['newer', 'older'])
  expect(items[0]).toHaveTextContent('01 / 02')
})

test('shows the API error message when creating a post fails', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/users') return jsonResponse(200, { users: [] })
      return init?.method === 'POST'
        ? jsonResponse(400, { error: 'caption is required' })
        : jsonResponse(200, { posts: [] })
    }),
  )
  render(<App />)

  await userEvent.type(screen.getByLabelText('Caption'), 'x')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  expect(await screen.findByRole('alert')).toHaveTextContent('caption is required')
})

test('prepends the created post after a successful submit', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/users') return jsonResponse(200, { users: [] })
      return init?.method === 'POST'
        ? jsonResponse(201, { id: '3', caption: 'brand new', created_at: now })
        : jsonResponse(200, { posts: [{ id: '1', caption: 'existing', created_at: now }] })
    }),
  )
  render(<App />)
  await screen.findByText('existing')

  await userEvent.type(screen.getByLabelText('Caption'), 'brand new')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  await screen.findByText('brand new')
  const items = screen.getAllByRole('listitem')
  expect(items[0]).toHaveTextContent('brand new')
  expect(screen.getByLabelText('Caption')).toHaveValue('')
})

test('creates profile, follows another person, and loads Home Feed', async () => {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/posts' && !init?.method) {
      return jsonResponse(200, { posts: [] })
    }
    if (url === '/api/users' && !init?.method) {
      return jsonResponse(200, {
        users: [{ id: 'u-alice', username: 'alice', display_name: 'Alice', created_at: now }],
      })
    }
    if (url === '/api/users' && init?.method === 'POST') {
      return jsonResponse(201, { id: 'u-bob', username: 'bob', display_name: 'Bob', created_at: now })
    }
    if (url.endsWith('/followers')) {
      return jsonResponse(200, { follower_ids: [] })
    }
    if (url === '/api/users/u-alice/follow' && init?.method === 'POST') {
      return new Response(null, { status: 204 })
    }
    if (url === '/api/feed?user_id=u-bob') {
      return jsonResponse(200, {
        posts: [{ id: 'p-1', author_id: 'u-alice', caption: 'from alice', created_at: now }],
      })
    }
    return jsonResponse(404, { error: 'not found' })
  })
  vi.stubGlobal('fetch', fetchMock)

  render(<App />)

  await userEvent.type(screen.getByLabelText('Username'), 'bob')
  await userEvent.click(screen.getByRole('button', { name: 'Create profile' }))

  const followBtn = await screen.findByRole('button', { name: 'Follow' })
  await userEvent.click(followBtn)
  await screen.findByRole('button', { name: 'Unfollow' })

  await userEvent.click(screen.getByRole('tab', { name: 'Home Feed' }))
  await screen.findByText('from alice')
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('@alice')
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('Following')
})

test('allows quick-following a post author directly from the vertical action rail', async () => {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/posts' && !init?.method) {
      return jsonResponse(200, {
        posts: [{ id: 'p-1', author_id: 'u-alice', caption: 'sunset walk', created_at: now }],
      })
    }
    if (url === '/api/users' && !init?.method) {
      return jsonResponse(200, {
        users: [
          { id: 'u-alice', username: 'alice', display_name: 'Alice', created_at: now },
          { id: 'u-bob', username: 'bob', display_name: 'Bob', created_at: now },
        ],
      })
    }
    if (url.endsWith('/followers')) {
      return jsonResponse(200, { follower_ids: [] })
    }
    if (url === '/api/users/u-alice/follow' && init?.method === 'POST') {
      return new Response(null, { status: 204 })
    }
    return jsonResponse(404, { error: 'not found' })
  })
  vi.stubGlobal('fetch', fetchMock)

  render(<App />)
  await screen.findByText('sunset walk')

  await userEvent.selectOptions(screen.getByLabelText('Acting as'), 'u-bob')

  const railFollowBtn = await screen.findByRole('button', { name: 'Follow @alice' })
  await userEvent.click(railFollowBtn)

  expect(await screen.findByRole('button', { name: 'Unfollow @alice' })).toBeInTheDocument()
})

test('publishes as a profile without calling fan-out', async () => {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/posts' && init?.method === 'POST') {
      return jsonResponse(201, { id: 'p-1', author_id: 'u-alice', caption: 'hello', created_at: now })
    }
    if (url === '/api/posts') return jsonResponse(200, { posts: [] })
    if (url === '/api/users' && init?.method === 'POST') {
      return jsonResponse(201, { id: 'u-alice', username: 'alice', display_name: 'Alice', created_at: now })
    }
    if (url === '/api/users') return jsonResponse(200, { users: [] })
    if (url.endsWith('/followers')) return jsonResponse(200, { follower_ids: [] })
    return jsonResponse(404, { error: 'not found' })
  })
  vi.stubGlobal('fetch', fetchMock)
  render(<App />)

  await userEvent.type(screen.getByLabelText('Username'), 'alice')
  await userEvent.click(screen.getByRole('button', { name: 'Create profile' }))
  await screen.findByText('Posting as @alice')
  await userEvent.type(screen.getByLabelText('Caption'), 'hello')
  await userEvent.click(screen.getByRole('button', { name: 'Post' }))

  expect((await screen.findByRole('status')).textContent).toBe('Published')
  expect(fetchMock.mock.calls.filter(([url]) => url.includes('/fanout'))).toEqual([])
})

test('opens the Notifications tab', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      if (url === '/api/posts') {
        return jsonResponse(200, { posts: [{ id: 'p-1', caption: 'visible on all posts', created_at: now }] })
      }
      if (url === '/api/users') {
        return jsonResponse(200, {
          users: [
            { id: 'u-alice', username: 'alice', display_name: 'Alice', created_at: now },
            { id: 'u-bob', username: 'bob', display_name: 'Bob', created_at: now },
          ],
        })
      }
      if (url.endsWith('/followers')) {
        return jsonResponse(200, { follower_ids: [] })
      }
      if (url === '/api/notifications?user_id=u-alice') {
        return jsonResponse(200, {
          notifications: [{ id: 'n-1', type: 'user.followed', actor_id: 'u-bob', created_at: now }],
        })
      }
      return jsonResponse(404, { error: 'not found' })
    }),
  )

  render(<App />)
  await screen.findByText('visible on all posts')
  await userEvent.selectOptions(screen.getByLabelText('Acting as'), 'u-alice')

  const notifTab = screen.getByRole('tab', { name: 'Notifications' })
  await userEvent.click(notifTab)

  expect(notifTab).toHaveAttribute('aria-selected', 'true')
  expect(await screen.findByText('Bob followed you')).toBeInTheDocument()
  expect(screen.queryByText('visible on all posts')).not.toBeInTheDocument()

  await userEvent.click(screen.getByRole('tab', { name: /All Posts/ }))
  expect(await screen.findByText('visible on all posts')).toBeInTheDocument()
})
