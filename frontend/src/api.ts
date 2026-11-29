export type User = {
  id: string
  username: string
  display_name: string
  created_at: string
}

export type Post = {
  id: string
  author_id?: string
  caption: string
  created_at: string
}

// Relative paths: same origin locally (Vite proxy) and in AWS (CloudFront routes /api/*).
async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, init)
  if (res.status === 204) {
    return undefined as T
  }
  const body = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error(body.error ?? `request failed (${res.status})`)
  }
  return body as T
}

export async function listUsers(): Promise<User[]> {
  const { users } = await request<{ users: User[] }>('/api/users')
  return users ?? []
}

export async function createUser(username: string, displayName?: string): Promise<User> {
  return request<User>('/api/users', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, display_name: displayName ?? '' }),
  })
}

export async function listFollowers(userId: string): Promise<string[]> {
  const { follower_ids } = await request<{ follower_ids: string[] }>(
    `/api/users/${encodeURIComponent(userId)}/followers`,
  )
  return follower_ids ?? []
}

export async function followUser(followeeId: string, followerId: string): Promise<void> {
  await request<void>(`/api/users/${encodeURIComponent(followeeId)}/follow`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ follower_id: followerId }),
  })
}

export async function unfollowUser(followeeId: string, followerId: string): Promise<void> {
  await request<void>(
    `/api/users/${encodeURIComponent(followeeId)}/follow?follower_id=${encodeURIComponent(followerId)}`,
    { method: 'DELETE' },
  )
}

export async function listPosts(): Promise<Post[]> {
  const { posts } = await request<{ posts: Post[] }>('/api/posts')
  return posts ?? []
}

export async function createPost(caption: string, authorId?: string): Promise<Post> {
  return request<Post>('/api/posts', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(authorId ? { caption, author_id: authorId } : { caption }),
  })
}

// Temporary Milestone 2A fan-out trigger; Milestone 2B replaces this with an SNS/SQS consumer.
export async function fanoutPost(authorId: string, postId: string): Promise<{ fanned_out_to: number }> {
  return request<{ fanned_out_to: number }>('/api/feed/fanout', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ author_id: authorId, post_id: postId }),
  })
}

export async function getFeed(userId: string): Promise<Post[]> {
  const { posts } = await request<{ posts: Post[] }>(
    `/api/feed?user_id=${encodeURIComponent(userId)}`,
  )
  return posts ?? []
}
