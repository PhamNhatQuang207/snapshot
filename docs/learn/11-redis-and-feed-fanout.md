# 11 · Redis and Feed Fan-Out

## What it is

**Redis** is an in-memory key-value data structure store: instead of reading rows off a disk with SQL queries, Redis holds lists, sets, hashes, and sorted sets directly in RAM so reads take sub-millisecond time.

**Feed fan-out** is how social networks build your home feed. Think of two ways to deliver a newspaper:
- **Fan-out on read (pull):** Every time you open the app, the server looks up everyone you follow, queries their recent posts from Postgres, merges them, and sorts them. Simple to write, slow when reading.
- **Fan-out on write (push):** As soon as Alice publishes a post, we drop a copy of that post ID into the personal mailbox (`feed:v2:<user_id>` in Redis) of every follower. When Bob opens the app, his feed is already pre-assembled in Redis — one `ZREVRANGE` read away.

## Why big tech uses it

- **Fast reads on the hottest path:** Users open their home feed far more often than they publish posts. Pre-computing each user's timeline in Redis avoids expensive multi-table `JOIN`s on RDS Postgres under load.
- **The celebrity trade-off (hybrid fan-out):** Pushing to 50 followers takes microseconds; pushing to 50 million followers for one celebrity post would flood queues and Redis memory. At Instagram/Twitter scale, big tech uses **fan-out on write** for normal accounts and **fan-out on read** for celebrities, merging both at read time.
- **Store IDs, hydrate at read time:** Putting full post JSON into every follower's Redis feed duplicates data and goes stale whenever a post is edited or deleted. Storing only post IDs and batch-hydrating them with one `GetPosts` gRPC call keeps Redis tiny and data fresh.
- **Redis pipelining:** Sending `ZADD` + `ZREMRANGEBYRANK` for 500 followers one-by-one costs 1,000 network round-trips. Pipelining batches all commands into a single round-trip.

## How it's wired here

- **One sorted set per user (`feed:v2:<user_id>`):** the post ID is the member and its creation time is the score. `RedisStore.AddToFeeds` uses a pipeline to `ZADD` the post, then `ZREMRANGEBYRANK` to keep only the newest 100 (`MaxFeedLen`).
- **Why we moved from lists (Milestone 2B):** SQS can deliver a message twice or out of order. With a list, each repeat used a slot, and a late post appeared at the top. A sorted set keeps each post once, in order of creation time.
- **Scores use microseconds**, like Postgres, so two posts created almost together stay in order. A Redis score is a `float64`. It can hold whole numbers exactly up to about 9 × 10¹⁵, and today's microsecond times are about 1.8 × 10¹⁵.
- **`v2` in the key:** the old keys are lists, and Redis returns `WRONGTYPE` if you use sorted-set commands on them.
- **Read path (`GET /api/feed?user_id=...`):**
  1. Reads up to 50 post IDs, newest first, via `ZREVRANGE` from Redis (returns `[]` immediately if empty without hitting `post-service`).
  2. Batch-hydrates those IDs over gRPC via `PostService.GetPosts` with a 3-second context deadline and client-side `round_robin` load balancing.
  3. Reconstructs the response in Redis order and omits deleted/missing IDs; maps gRPC `DeadlineExceeded` to HTTP `504` and other upstream failures to `502`.
- **Write path:** each `post.created` event makes `feed-service` get the author's followers over gRPC and add the post to their feeds. Milestone 2A's temporary public endpoint, `POST /api/feed/fanout`, has been removed. See note 13.
- **TLS ready:** `REDIS_TLS=true` enables TLS 1.2+ for AWS ElastiCache in-transit encryption while keeping plain TCP for local Docker Compose.

## Interview talking points

- "Social feeds are read-heavy, so we use fan-out-on-write into capped Redis sorted sets (`ZADD` + `ZREMRANGEBYRANK` in a pipeline), so timeline reads are fast. Each feed holds at most 100 posts."
- "To avoid stale cached content and huge Redis memory bills, Redis stores only post IDs; the read path batch-hydrates full post objects over gRPC (`GetPosts`)."
- "Fan-out-on-write breaks down for high-follower celebrities — in production we switch to a hybrid model (fan-out on write for normal users, pull-on-read for celebrities)."
- "Every gRPC call from `feed-service` enforces a strict context deadline and translates `DeadlineExceeded` to `504 Gateway Timeout` so a slow downstream service never ties up worker goroutines."

## How to tear down

Nothing is deployed on AWS in this step yet. Locally, any ephemeral Redis test container stops cleanly with `docker stop <name>`. When ElastiCache Redis is added to `infra/env` in Task 7, `make down` destroys it cleanly.
