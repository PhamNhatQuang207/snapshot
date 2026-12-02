CREATE SCHEMA IF NOT EXISTS users;

CREATE TABLE IF NOT EXISTS users.users (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  username     text NOT NULL UNIQUE,
  display_name text NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 64),
  created_at   timestamptz NOT NULL DEFAULT now()
);

-- Usernames come from login tokens: Cognito allows up to 128 characters. Dropping and re-adding
-- the check by name also upgrades tables created by older versions (limit 32).
ALTER TABLE users.users DROP CONSTRAINT IF EXISTS users_username_check;
ALTER TABLE users.users ADD CONSTRAINT users_username_check CHECK (octet_length(username) BETWEEN 1 AND 128);

CREATE TABLE IF NOT EXISTS users.follows (
  follower_id uuid NOT NULL REFERENCES users.users(id) ON DELETE CASCADE,
  followee_id uuid NOT NULL REFERENCES users.users(id) ON DELETE CASCADE,
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (follower_id, followee_id),
  CHECK (follower_id <> followee_id)
);

CREATE INDEX IF NOT EXISTS follows_followee_idx ON users.follows (followee_id);
