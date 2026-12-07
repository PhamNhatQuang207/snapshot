CREATE SCHEMA IF NOT EXISTS posts;
CREATE TABLE IF NOT EXISTS posts.posts (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  author_id  text NOT NULL DEFAULT '',
  caption    text NOT NULL CHECK (char_length(caption) BETWEEN 1 AND 2200),
  media_key  text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS author_id text NOT NULL DEFAULT '';
ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS media_key text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS posts_created_at_idx ON posts.posts (created_at DESC);

-- Events waiting to be announced. Each is saved in the same transaction as its post, so neither
-- can exist without the other. payload is text (not jsonb) so every retry sends the same bytes.
CREATE TABLE IF NOT EXISTS posts.outbox (
  id              uuid PRIMARY KEY,
  event_type      text NOT NULL,
  payload         text NOT NULL,
  created_at      timestamptz NOT NULL DEFAULT now(),
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  sent_at         timestamptz
);
-- The trace the event was saved in (W3C traceparent etc.), so the publish, which happens later and
-- maybe in another pod, joins that trace. Rows from before tracing existed get '{}' and start a new one.
ALTER TABLE posts.outbox ADD COLUMN IF NOT EXISTS trace_context jsonb NOT NULL DEFAULT '{}'::jsonb;
CREATE INDEX IF NOT EXISTS outbox_unsent_idx ON posts.outbox (next_attempt_at, created_at) WHERE sent_at IS NULL;
