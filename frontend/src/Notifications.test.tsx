import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import type { User } from './api'
import Notifications from './Notifications'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((res) => {
    resolve = res
  })
  return { promise, resolve }
}

// Each user's token is "tok-<id>", so a request shows whose inbox it asked for.
const tokenFor = (id: string) => async () => `tok-${id}`
const bearer = (init?: RequestInit) => new Headers(init?.headers).get('Authorization')

const now = new Date().toISOString()
const users: User[] = [
  { id: 'u-alice', username: 'alice', display_name: 'Alice', created_at: now },
  { id: 'u-bob', username: 'bob', display_name: 'Bob', created_at: now },
  { id: 'u-chi', username: 'chi', display_name: 'Chi', created_at: now },
]

test('lists notifications in API order', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      if (url === '/api/notifications' && bearer(init) === 'Bearer tok-u-alice') {
        return jsonResponse(200, {
          notifications: [
            { id: 'e2', type: 'user.followed', actor_id: 'u-bob', created_at: now },
            { id: 'e1', type: 'user.followed', actor_id: 'u-chi', created_at: now },
          ],
        })
      }
      return jsonResponse(404, { error: 'not found' })
    }),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)

  const items = await screen.findAllByRole('listitem')
  expect(items).toHaveLength(2)
  expect(items[0]).toHaveTextContent('Bob followed you')
  expect(items[1]).toHaveTextContent('Chi followed you')
  for (const item of items) {
    const timeEl = item.querySelector('time')
    expect(timeEl).not.toBeNull()
    expect(timeEl?.textContent?.trim()).not.toBe('')
  }
})

test('shows Someone for an unknown follower', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      jsonResponse(200, {
        notifications: [{ id: 'e1', type: 'user.followed', actor_id: 'u-unknown', created_at: now }],
      }),
    ),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  expect(await screen.findByText('Someone followed you')).toBeInTheDocument()
})

test('renders new post notifications', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      jsonResponse(200, {
        notifications: [
          { id: 'e2', type: 'post.created', actor_id: 'u-bob', post_id: 'p1', created_at: now },
          { id: 'e1', type: 'post.created', actor_id: 'u-unknown', post_id: 'p2', created_at: now },
        ],
      }),
    ),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  const items = await screen.findAllByRole('listitem')
  expect(items).toHaveLength(2)
  expect(items[0]).toHaveTextContent('Bob shared a new moment')
  expect(items[1]).toHaveTextContent('Someone shared a new moment')
})

test('shows an empty inbox', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => jsonResponse(200, { notifications: [] })),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  expect(await screen.findByText('No notifications yet')).toBeInTheDocument()
})

test('asks you to log in', async () => {
  const fetchMock = vi.fn()
  vi.stubGlobal('fetch', fetchMock)
  const onLogin = vi.fn()

  render(<Notifications userId="" users={users} getToken={async () => null} onLogin={onLogin} />)
  await userEvent.click(screen.getByRole('button', { name: 'Log in' }))

  expect(onLogin).toHaveBeenCalledTimes(1)
  expect(fetchMock).not.toHaveBeenCalled()
})

test('sends the token and no user_id', async () => {
  const fetchMock = vi.fn(async () => jsonResponse(200, { notifications: [] }))
  vi.stubGlobal('fetch', fetchMock)

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor('u-alice')} onLogin={() => {}} />)
  expect(await screen.findByText('No notifications yet')).toBeInTheDocument()
  const calls = fetchMock.mock.calls as unknown as [string, RequestInit][]
  expect(calls[0][0]).toBe('/api/notifications')
  expect(bearer(calls[0][1])).toBe('Bearer tok-u-alice')
})

test('a 401 says the session expired', async () => {
  vi.stubGlobal('fetch', vi.fn(async () => jsonResponse(401, { error: 'unauthorized' })))

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor('u-alice')} onLogin={() => {}} />)
  expect(await screen.findByRole('alert')).toHaveTextContent('Session expired, log in again')
})

test('refreshes', async () => {
  let count = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      count += 1
      return jsonResponse(200, {
        notifications:
          count === 1
            ? [{ id: 'e1', type: 'user.followed', actor_id: 'u-bob', created_at: now }]
            : [
                { id: 'e2', type: 'user.followed', actor_id: 'u-chi', created_at: now },
                { id: 'e1', type: 'user.followed', actor_id: 'u-bob', created_at: now },
              ],
      })
    }),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  expect(await screen.findByText('Bob followed you')).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Refresh notifications' }))
  expect(await screen.findByText('Chi followed you')).toBeInTheDocument()
})

test('shows an error and can retry', async () => {
  let attempt = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => {
      attempt += 1
      if (attempt === 1) {
        return jsonResponse(503, { error: 'notifications unavailable' })
      }
      return jsonResponse(200, {
        notifications: [{ id: 'e1', type: 'user.followed', actor_id: 'u-bob', created_at: now }],
      })
    }),
  )

  render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  expect(await screen.findByRole('alert')).toHaveTextContent('notifications unavailable')
  expect(screen.queryByText('Loading notifications...')).not.toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Refresh notifications' }))
  expect(await screen.findByText('Bob followed you')).toBeInTheDocument()
  expect(screen.queryByRole('alert')).not.toBeInTheDocument()
})

test("never shows another profile's inbox", async () => {
  const aliceInitial = deferred<Response>()
  const bobInitial = deferred<Response>()
  const aliceRefresh = deferred<Response>()
  const bobAfterRefresh = deferred<Response>()

  let aliceCalls = 0
  let bobCalls = 0
  vi.stubGlobal(
    'fetch',
    vi.fn((url: string, init?: RequestInit) => {
      if (url === '/api/notifications' && bearer(init) === 'Bearer tok-u-alice') {
        aliceCalls += 1
        if (aliceCalls === 1) return aliceInitial.promise
        if (aliceCalls === 2) return Promise.resolve(jsonResponse(200, { notifications: [{ id: 'a-shown', type: 'user.followed', actor_id: 'u-chi', created_at: now }] }))
        return aliceRefresh.promise
      }
      if (url === '/api/notifications' && bearer(init) === 'Bearer tok-u-bob') {
        bobCalls += 1
        return bobCalls === 1 ? bobInitial.promise : bobAfterRefresh.promise
      }
      return Promise.resolve(jsonResponse(404, { error: 'not found' }))
    }),
  )

  // 1) Initial load for Alice delayed, switch to Bob which resolves first, then Alice resolves late.
  const { rerender } = render(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  rerender(<Notifications userId="u-bob" users={users} getToken={tokenFor("u-bob")} onLogin={() => {}} />)

  bobInitial.resolve(jsonResponse(200, { notifications: [{ id: 'b1', type: 'user.followed', actor_id: 'u-alice', created_at: now }] }))
  expect(await screen.findByText('Alice followed you')).toBeInTheDocument()

  aliceInitial.resolve(jsonResponse(200, { notifications: [{ id: 'a1', type: 'user.followed', actor_id: 'u-chi', created_at: now }] }))
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0))
  })
  expect(screen.queryByText('Chi followed you')).not.toBeInTheDocument()
  expect(screen.getByText('Alice followed you')).toBeInTheDocument()

  // 2) Once Alice's inbox is showing, switching to Bob hides it before Bob's response arrives.
  rerender(<Notifications userId="u-alice" users={users} getToken={tokenFor("u-alice")} onLogin={() => {}} />)
  expect(await screen.findByText('Chi followed you')).toBeInTheDocument()

  // 3) Trigger a delayed Refresh on Alice, then switch to Bob.
  await userEvent.click(screen.getByRole('button', { name: 'Refresh notifications' }))
  rerender(<Notifications userId="u-bob" users={users} getToken={tokenFor("u-bob")} onLogin={() => {}} />)
  expect(screen.queryByText('Chi followed you')).not.toBeInTheDocument()

  bobAfterRefresh.resolve(jsonResponse(200, { notifications: [{ id: 'b2', type: 'user.followed', actor_id: 'u-alice', created_at: now }] }))
  expect(await screen.findByText('Alice followed you')).toBeInTheDocument()

  aliceRefresh.resolve(jsonResponse(200, { notifications: [{ id: 'a2', type: 'user.followed', actor_id: 'u-chi', created_at: now }] }))
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0))
  })
  expect(screen.queryByText('Chi followed you')).not.toBeInTheDocument()
  expect(screen.getByText('Alice followed you')).toBeInTheDocument()
})

test('asks for a fresh people list once when the inbox names someone new', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      jsonResponse(200, {
        notifications: [{ id: 'e1', type: 'user.followed', actor_id: 'u-new', created_at: now }],
      }),
    ),
  )
  const onUnknownActors = vi.fn()

  render(
    <Notifications userId="u-alice" users={users} getToken={tokenFor('u-alice')} onLogin={() => {}} onUnknownActors={onUnknownActors} />,
  )
  expect(await screen.findByText('Someone followed you')).toBeInTheDocument()
  expect(onUnknownActors).toHaveBeenCalledTimes(1)
})

test('does not ask for a fresh people list when everyone is known', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () =>
      jsonResponse(200, {
        notifications: [{ id: 'e1', type: 'user.followed', actor_id: 'u-bob', created_at: now }],
      }),
    ),
  )
  const onUnknownActors = vi.fn()

  render(
    <Notifications userId="u-alice" users={users} getToken={tokenFor('u-alice')} onLogin={() => {}} onUnknownActors={onUnknownActors} />,
  )
  expect(await screen.findByText('Bob followed you')).toBeInTheDocument()
  expect(onUnknownActors).not.toHaveBeenCalled()
})
