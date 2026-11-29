CREATE SCHEMA IF NOT EXISTS users;

CREATE TABLE IF NOT EXISTS users.users (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username     text NOT NULL UNIQUE CHECK (char_length(username) BETWEEN 1 AND 32),
  display_name text NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 64),
  created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS users.follows (
  follower_id uuid NOT NULL REFERENCES users.users(id) ON DELETE CASCADE,
  followee_id uuid NOT NULL REFERENCES users.users(id) ON DELETE CASCADE,
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (follower_id, followee_id),
  CHECK (follower_id <> followee_id)
);

CREATE INDEX IF NOT EXISTS follows_followee_idx ON users.follows (followee_id);
