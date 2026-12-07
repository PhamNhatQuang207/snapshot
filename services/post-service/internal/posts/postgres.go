package posts

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PhamNhatQuang207/snapshot/pkg/telemetry"
	"github.com/exaring/otelpgx"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

// PostgresStore is the production Store, backed by a pgx connection pool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse postgres URL: %w", err)
	}
	cfg.ConnConfig.Tracer = otelpgx.NewTracer() // a span per SQL query
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open postgres pool: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

// Migrate applies the embedded schema. Every statement is idempotent, so running it
// on each start (and from several pods at once) is safe.
//
// Every pod runs it at startup. Two pods starting on a brand-new database would race on
// CREATE ... IF NOT EXISTS (both see "missing", one fails), so the schema is applied inside a
// transaction holding a Postgres advisory lock: pods take turns, and the second finds it done.
func (s *PostgresStore) Migrate(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", migrateLockKey); err != nil {
			return fmt.Errorf("migrate lock: %w", err)
		}
		if _, err := tx.Exec(ctx, schemaSQL); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		return nil
	})
}

// migrateLockKey names post-service's migration lock (any constant unique to this service).
const migrateLockKey int64 = 7_201_002

func (s *PostgresStore) Close() { s.pool.Close() }

func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Create saves the post. If it has an author, it also saves a post.created event in the same
// transaction, so a crash can't leave a post that is never announced. A post without an
// author has no followers to tell.
func (s *PostgresStore) Create(ctx context.Context, authorID, caption, mediaKey string) (Post, error) {
	var p Post
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`INSERT INTO posts.posts (author_id, caption, media_key) VALUES ($1, $2, $3) RETURNING id::text, author_id, caption, media_key, created_at`,
			authorID, caption, mediaKey,
		).Scan(&p.ID, &p.AuthorID, &p.Caption, &p.MediaKey, &p.CreatedAt); err != nil {
			return fmt.Errorf("insert post: %w", err)
		}
		if authorID == "" {
			return nil
		}
		event := NewPostCreated(uuid.NewString(), p)
		payload, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("encode event: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO posts.outbox (id, event_type, payload, trace_context) VALUES ($1, $2, $3, $4)`,
			event.ID, event.Type, string(payload), telemetry.Carrier(ctx),
		); err != nil {
			return fmt.Errorf("insert outbox event: %w", err)
		}
		return nil
	})
	if err != nil {
		return Post{}, err
	}
	return WithMedia(p), nil
}

func (s *PostgresStore) ListRecent(ctx context.Context, limit int) ([]Post, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, author_id, caption, media_key, created_at FROM posts.posts ORDER BY created_at DESC, id DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list posts: %w", err)
	}
	defer rows.Close()

	posts := []Post{}
	for rows.Next() {
		var p Post
		if err := rows.Scan(&p.ID, &p.AuthorID, &p.Caption, &p.MediaKey, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan post: %w", err)
		}
		posts = append(posts, WithMedia(p))
	}
	return posts, rows.Err()
}

func mapInvalidID(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return ErrInvalidID
	}
	return err
}

func (s *PostgresStore) GetByIDs(ctx context.Context, ids []string) ([]Post, error) {
	if len(ids) == 0 {
		return []Post{}, nil
	}
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, author_id, caption, media_key, created_at FROM posts.posts WHERE id = ANY($1::uuid[]) ORDER BY created_at DESC, id DESC`,
		ids,
	)
	if err != nil {
		if mapped := mapInvalidID(err); errors.Is(mapped, ErrInvalidID) {
			return nil, ErrInvalidID
		}
		return nil, fmt.Errorf("get posts by ids: %w", err)
	}
	defer rows.Close()

	posts := []Post{}
	for rows.Next() {
		var p Post
		if err := rows.Scan(&p.ID, &p.AuthorID, &p.Caption, &p.MediaKey, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan post: %w", err)
		}
		posts = append(posts, WithMedia(p))
	}
	if err := rows.Err(); err != nil {
		if mapped := mapInvalidID(err); errors.Is(mapped, ErrInvalidID) {
			return nil, ErrInvalidID
		}
		return nil, fmt.Errorf("get posts by ids: %w", err)
	}
	return posts, nil
}
