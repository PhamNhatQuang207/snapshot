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
  image_url?: string
  thumb_url?: string
  created_at: string
}

export type UploadURLResponse = {
  upload_url: string
  media_key: string
}

export type Notification = {
  id: string
  type: string
  actor_id: string
  post_id?: string
  created_at: string
}

/** The API said 401: the login is missing or no longer valid. */
export class UnauthorizedError extends Error {
  constructor() {
    super('Session expired, log in again')
    this.name = 'UnauthorizedError'
  }
}

// Relative paths: same origin locally (Vite proxy) and in AWS (CloudFront routes /api/*).
// With a token, the request carries `Authorization: Bearer <token>`.
async function request<T>(path: string, init: RequestInit = {}, token?: string): Promise<T> {
  const headers = new Headers(init.headers)
  if (token) headers.set('Authorization', `Bearer ${token}`)
  const res = await fetch(path, { ...init, headers })
  if (res.status === 401) {
    throw new UnauthorizedError()
  }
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

/** Your own profile; the first call after signing up creates it. */
export async function getMe(token: string): Promise<User> {
  return request<User>('/api/me', {}, token)
}

export async function listFollowers(userId: string): Promise<string[]> {
  const { follower_ids } = await request<{ follower_ids: string[] }>(
    `/api/users/${encodeURIComponent(userId)}/followers`,
  )
  return follower_ids ?? []
}

export async function followUser(followeeId: string, token: string): Promise<void> {
  await request<void>(`/api/users/${encodeURIComponent(followeeId)}/follow`, { method: 'POST' }, token)
}

export async function unfollowUser(followeeId: string, token: string): Promise<void> {
  await request<void>(`/api/users/${encodeURIComponent(followeeId)}/follow`, { method: 'DELETE' }, token)
}

export async function listPosts(): Promise<Post[]> {
  const { posts } = await request<{ posts: Post[] }>('/api/posts')
  return posts ?? []
}

export async function requestUploadUrl(
  contentType: string,
  sizeBytes: number,
  token: string,
): Promise<UploadURLResponse> {
  return request<UploadURLResponse>(
    '/api/posts/upload-url',
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ content_type: contentType, size_bytes: sizeBytes }),
    },
    token,
  )
}

export async function uploadFileToPresignedUrl(uploadUrl: string, file: File): Promise<void> {
  const res = await fetch(uploadUrl, {
    method: 'PUT',
    headers: { 'Content-Type': file.type },
    body: file,
  })
  if (!res.ok) {
    throw new Error(`photo upload failed (${res.status})`)
  }
}

export async function createPost(caption: string, token: string, mediaKey?: string): Promise<Post> {
  const payload = mediaKey ? { caption, media_key: mediaKey } : { caption }
  return request<Post>(
    '/api/posts',
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    },
    token,
  )
}

/** Your own Home Feed. */
export async function getFeed(token: string): Promise<Post[]> {
  const { posts } = await request<{ posts: Post[] }>('/api/feed', {}, token)
  return posts ?? []
}

/** Your own inbox. */
export async function listNotifications(token: string): Promise<Notification[]> {
  const { notifications } = await request<{ notifications: Notification[] }>('/api/notifications', {}, token)
  return notifications ?? []
}
