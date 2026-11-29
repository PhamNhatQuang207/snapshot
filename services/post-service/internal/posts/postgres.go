package posts

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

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
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open postgres pool: %w", err)
	}
	return &PostgresStore{pool: pool}, nil
}

// Migrate applies the embedded schema. Every statement is idempotent, so running it
// on each start (and from several pods at once) is safe.
func (s *PostgresStore) Migrate(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, schemaSQL); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func (s *PostgresStore) Close() { s.pool.Close() }

func (s *PostgresStore) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *PostgresStore) Create(ctx context.Context, authorID, caption string) (Post, error) {
	var p Post
	err := s.pool.QueryRow(ctx,
		`INSERT INTO posts.posts (author_id, caption) VALUES ($1, $2) RETURNING id::text, author_id, caption, created_at`,
		authorID, caption,
	).Scan(&p.ID, &p.AuthorID, &p.Caption, &p.CreatedAt)
	if err != nil {
		return Post{}, fmt.Errorf("insert post: %w", err)
	}
	return p, nil
}

func (s *PostgresStore) ListRecent(ctx context.Context, limit int) ([]Post, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, author_id, caption, created_at FROM posts.posts ORDER BY created_at DESC, id DESC LIMIT $1`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list posts: %w", err)
	}
	defer rows.Close()

	posts := []Post{}
	for rows.Next() {
		var p Post
		if err := rows.Scan(&p.ID, &p.AuthorID, &p.Caption, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan post: %w", err)
		}
		posts = append(posts, p)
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
		`SELECT id::text, author_id, caption, created_at FROM posts.posts WHERE id = ANY($1::uuid[]) ORDER BY created_at DESC, id DESC`,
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
		if err := rows.Scan(&p.ID, &p.AuthorID, &p.Caption, &p.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan post: %w", err)
		}
		posts = append(posts, p)
	}
	if err := rows.Err(); err != nil {
		if mapped := mapInvalidID(err); errors.Is(mapped, ErrInvalidID) {
			return nil, ErrInvalidID
		}
		return nil, fmt.Errorf("get posts by ids: %w", err)
	}
	return posts, nil
}
