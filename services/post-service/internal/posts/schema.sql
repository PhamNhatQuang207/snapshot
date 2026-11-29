CREATE SCHEMA IF NOT EXISTS posts;
CREATE TABLE IF NOT EXISTS posts.posts (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  author_id  text NOT NULL DEFAULT '',
  caption    text NOT NULL CHECK (char_length(caption) BETWEEN 1 AND 2200),
  created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE posts.posts ADD COLUMN IF NOT EXISTS author_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS posts_created_at_idx ON posts.posts (created_at DESC);
